package lsp_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/channel"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"
	"github.com/simon-lentz/yammm/internal/lsp/workspace"
)

// logBuffer holds a server's log. It is safe for concurrent use.
type logBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func (b *logBuffer) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(b, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// session is a server that runs, its log, and the client's end of its input and output. It belongs to one
// [synctest] bubble.
type session struct {
	*lsp.Server
	log   *logBuffer
	input *io.PipeWriter
	ended chan error // what the run returned
	conn  channel.Channel
}

// newServer returns a server that is not running, and its log.
func newServer(t *testing.T, cfg lsp.Config) (*lsp.Server, *logBuffer) {
	t.Helper()
	log := &logBuffer{}
	return lsp.NewServer(log.logger(), cfg), log
}

// start runs a server until the test ends.
func start(t *testing.T, cfg lsp.Config) *session {
	t.Helper()
	s := &session{ended: make(chan error, 1)}
	s.Server, s.log = newServer(t, cfg)
	fromClient, input := io.Pipe()
	output, toClient := io.Pipe()
	s.input, s.conn = input, channel.LSP(output, input)
	run := make(chan struct{})
	go func() {
		defer close(run)
		s.ended <- s.Run(fromClient, toClient)
	}()
	t.Cleanup(func() {
		_ = s.Close()
		_ = input.Close()
		_ = output.Close()
		<-run
	})
	return s
}

// end returns what the run returned, which must have ended.
func (s *session) end(t *testing.T) error {
	t.Helper()
	synctest.Wait()
	select {
	case err := <-s.ended:
		return err
	default:
		require.Fail(t, "the session goes on")
		return nil
	}
}

// message is one message a server wrote.
type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *jrpc2.Error    `json:"error,omitempty"`
}

// code returns the message's ID and its error code, which is 0 for a result. The method no handler takes follows.
func (m message) code() string {
	if m.Error == nil {
		return fmt.Sprintf("%s 0", m.ID)
	}
	if m.Error.Code == jrpc2.MethodNotFound {
		return fmt.Sprintf("%s %d %s", m.ID, m.Error.Code, m.Error.Data)
	}
	return fmt.Sprintf("%s %d", m.ID, m.Error.Code)
}

// wire is a client that writes its messages as text.
type wire struct {
	*session
	mu   sync.Mutex
	read []message
}

func startWire(t *testing.T, cfg lsp.Config) *wire {
	t.Helper()
	w := &wire{session: start(t, cfg)}
	go func() {
		for {
			body, err := w.conn.Recv()
			if err != nil {
				return
			}
			var m message
			if err := json.Unmarshal(body, &m); err != nil {
				m.Method = fmt.Sprintf("not a message: %q", body)
			}
			w.mu.Lock()
			w.read = append(w.read, m)
			w.mu.Unlock()
		}
	}()
	return w
}

// exchange sends bodies, waits until the server is idle, and returns what it wrote since the last exchange.
func (w *wire) exchange(t *testing.T, bodies ...string) []message {
	t.Helper()
	for _, body := range bodies {
		require.NoError(t, w.conn.Send([]byte(body)))
	}
	synctest.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	read := w.read
	w.read = nil
	return read
}

// codes is [wire.exchange] with each message as its [message.code].
func (w *wire) codes(t *testing.T, bodies ...string) []string {
	t.Helper()
	var codes []string
	for _, m := range w.exchange(t, bodies...) {
		require.Empty(t, m.Method)
		codes = append(codes, m.code())
	}
	return codes
}

// editor is a client of the features, whose session is initialized. It records the diagnostics it is sent.
type editor struct {
	*session
	testutil.NotificationCollector
	client *jrpc2.Client
}

// startEditor starts a server for a client whose workspace folders are folders.
func startEditor(t *testing.T, cfg lsp.Config, folders ...string) *editor {
	t.Helper()
	e := &editor{session: start(t, cfg)}
	e.client = jrpc2.NewClient(e.conn, &jrpc2.ClientOptions{OnNotify: func(req *jrpc2.Request) {
		var params protocol.PublishDiagnosticsParams
		if err := req.UnmarshalParams(&params); err != nil {
			t.Errorf("%s does not decode: %v", req.Method(), err)
		}
		e.Notify(req.Method(), params)
	}})
	t.Cleanup(func() { _ = e.client.Close() })
	params := map[string]any{"processId": 1, "rootUri": nil, "capabilities": map[string]any{}}
	var open []map[string]string
	for _, folder := range folders {
		uri := lsputil.PathToURI(folder)
		params["rootUri"] = uri
		open = append(open, map[string]string{"uri": uri, "name": filepath.Base(folder)})
	}
	params["workspaceFolders"] = open
	e.request(t, "initialize", params, new(protocol.InitializeResult))
	e.notify(t, "initialized", nil)
	return e
}

func (e *editor) request(t *testing.T, method string, params, result any) {
	t.Helper()
	require.NoError(t, e.client.CallResult(t.Context(), method, params, result))
}

// notify sends a notification and waits until the server handled it.
func (e *editor) notify(t *testing.T, method string, params any) {
	t.Helper()
	require.NoError(t, e.client.Notify(t.Context(), method, params))
	synctest.Wait()
}

func (e *editor) open(t *testing.T, uri, language, text string) {
	t.Helper()
	e.notify(t, "textDocument/didOpen", &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, LanguageID: language, Version: 1, Text: text},
	})
}

// change sends a new text and waits until its analysis ended.
func (e *editor) change(t *testing.T, uri string, version protocol.Integer, changes ...protocol.ContentChange) {
	t.Helper()
	params := &protocol.DidChangeTextDocumentParams{ContentChanges: changes}
	params.TextDocument.URI, params.TextDocument.Version = uri, version
	e.notify(t, "textDocument/didChange", params)
	settle()
}

// settle waits until the scheduled analyses ended.
func settle() {
	time.Sleep(workspace.DefaultDebounceDelay)
	synctest.Wait()
}

// messages returns the messages of the diagnostics last sent for uri.
func (e *editor) messages(uri string) []string {
	var messages []string
	for _, d := range e.DiagnosticsFor(uri) {
		messages = append(messages, d.Message)
	}
	return messages
}

// outline returns the names of the document's top symbols.
func (e *editor) outline(t *testing.T, uri string) []string {
	t.Helper()
	var syms []protocol.DocumentSymbol
	e.request(t, "textDocument/documentSymbol", document(uri), &syms)
	var names []string
	for _, s := range syms {
		names = append(names, s.Name)
	}
	return names
}

func document(uri string) map[string]any {
	return map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: uri}}
}

func position(uri string, line, char uint32) protocol.TextDocumentPositionParams {
	return protocol.TextDocumentPositionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: line, Character: char},
	}
}

// openProject opens main.yammm, which imports lib.yammm, and cars.md, whose one block extends a type of its
// own. It returns their URIs.
func (e *editor) openProject(t *testing.T) (main, lib, cars string) {
	t.Helper()
	dir, err := filepath.Abs("testdata")
	require.NoError(t, err)
	uris := make(map[string]string)
	for name, language := range map[string]string{"main.yammm": "yammm", "cars.md": "markdown"} {
		path := filepath.Join(dir, name)
		text, err := os.ReadFile(path)
		require.NoError(t, err)
		uris[name] = lsputil.PathToURI(path)
		e.open(t, uris[name], language, string(text))
		require.Empty(t, e.messages(uris[name]))
	}
	return uris["main.yammm"], lsputil.PathToURI(filepath.Join(dir, "lib.yammm")), uris["cars.md"]
}
