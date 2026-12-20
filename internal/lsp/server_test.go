package lsp_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/channel"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// request returns the text of a request. more is further members, each with its leading comma.
func request(id any, method string, more ...string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%v,"method":%q%s}`, id, method, strings.Join(more, ""))
}

func notification(method string, more ...string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","method":%q%s}`, method, strings.Join(more, ""))
}

// badParams makes initialize fail.
const badParams = `,"params":{"capabilities":5}`

// Each step sends its messages together and draws answers, each an ID and an error code or 0. jrpc2 answers
// messages sent together in no fixed order.
func TestRun_JudgesEachMessageByTheSessionsState(t *testing.T) {
	t.Parallel()
	type step struct{ send, want []string }
	one := func(send, want string) step { return step{[]string{send}, []string{want}} }
	for name, steps := range map[string][]step{
		"a request before initialize": {
			one(request(7, "textDocument/hover"), "7 -32002"),
			one(request(7, "shutdown"), "7 -32002"),
			one(request(7, "initialize"), "7 0"),
		},
		"a request after shutdown": {
			one(request(1, "initialize"), "1 0"),
			one(request(2, "shutdown"), "2 0"),
			one(request(3, "textDocument/hover"), "3 -32600"),
			one(request(4, "shutdown"), "4 -32600"),
			one(request(5, "initialize"), "5 -32600"),
		},
		"a second initialize": {
			one(request(1, "initialize"), "1 0"),
			one(request(2, "initialize"), "2 -32600"),
			one(request(3, "textDocument/hover"), "3 0"),
		},
		"an initialize after a failed one": {
			one(request(1, "initialize", badParams), "1 -32602"),
			one(request(2, "textDocument/hover"), "2 -32002"),
			one(request(1, "initialize"), "1 0"),
			one(request(3, "initialize"), "3 -32600"),
		},
		"messages sent with initialize": {
			{[]string{request(1, "initialize"), request(1, "textDocument/hover"), request(2, "initialize")}, []string{"1 0", "1 0", "2 -32600"}},
		},
		"messages sent with an initialize that fails": {
			{[]string{request(1, "initialize", badParams), request(9, "no/such"), request(1, "initialize")}, []string{"1 -32602", "9 -32002", "1 0"}},
			one(request(9, "shutdown"), "9 0"),
		},
		"a refused message sent before initialize": {
			{[]string{`{"jsonrpc":"1.0","id":7,"method":"m"}`, request(1, "initialize"), request(2, "textDocument/hover")}, []string{"7 -32600", "1 0", "2 0"}},
		},
		"a notification named for a request": {
			{[]string{notification("initialize")}, nil},
			one(request(1, "textDocument/hover"), "1 -32002"),
			one(request(1, "initialize"), "1 0"),
			{[]string{notification("initialize"), notification("shutdown")}, nil},
			one(request(2, "textDocument/hover"), "2 0"),
		},
		"a method with no handler": {
			one(request(1, "initialize"), "1 0"),
			one(request(7, "no/such"), `7 -32601 "no/such"`),
			one(request(7, "rpc.serverInfo"), `7 -32601 "rpc.serverInfo"`),
			one(request(7, "exit"), `7 -32601 "exit"`),
			one(request(7, "shutdown"), "7 0"),
		},
		// A message jrpc2 runs is judged whatever members it holds.
		"a null error member": {
			one(request(1, "textDocument/hover", `,"error":null`), "1 -32002"),
			one(request(1, "initialize", `,"error":null`), "1 0"),
			one(request(2, "initialize", `,"error":null`), "2 -32600"),
			one(request(3, "shutdown", `,"error":null`), "3 0"),
			one(request(4, "textDocument/hover"), "4 -32600"),
		},
		// jrpc2 answers each of these itself, and none moves the state.
		"messages jrpc2 refuses": {
			one(`{"jsonrpc":2,"id":5,"method":"initialize"}`, "5 -32700"),
			one(`{"jsonrpc":"2.0","id":6,"method":5}`, "6 -32700"),
			one(request(7, "initialize", `,"error":5`), "7 -32700"),
			one(`5`, "null -32700"),
			one("", "null -32700"),
			one(`{"jsonrpc":"2.0","id":8`, "null -32700"),
			one(`[{"jsonrpc":"2.0","id":8`, "null -32700"),
			one(`{"jsonrpc":"1.0","id":9,"method":"initialize"}`, "9 -32600"),
			one(`{"id":9,"method":"initialize"}`, "9 -32600"),
			one(request(9, "initialize", `,"result":null`), "9 -32600"),
			one(request(9, "initialize", `,"x":1`), "9 -32600"),
			one(request(9, "initialize", `,"params":3`), "9 -32600"),
			one(request("true", "initialize"), "null -32600"),
			one(request(`{"k":1}`, "initialize"), "null -32600"),
			one(`null`, "null -32600"),
			one(`{"jsonrpc":"2.0","id":9}`, "9 -32600"),
			one(`{"jsonrpc":"2.0","id":9,"result":null}`, "9 -32600"),
			one(request(9, "initialize"), "9 0"),
			one(request(9, "shutdown", `,"x":1`), "9 -32600"),
			one(request(9, "shutdown"), "9 0"),
		},
		"a batch": {
			one("["+request(1, "initialize")+"]", "null -32600"),
			one(request(1, "initialize"), "1 0"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWire(t, lsp.Config{})
				for _, s := range steps {
					assert.ElementsMatch(t, s.want, w.codes(t, s.send...), "%s", s.send)
				}
			})
		})
	}
}

// Each request is text, and the golden holds each message the server writes, so the two hold the protocol's names.
func TestRun_TheMessagesOnTheWire(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const (
			text = "schema \"a\"\n\nabstract type Named {\n\tname String primary\n}\n\ntype Car extends Named {\n\tdoors  Integer\n}\n"
			twin = "type Named {\n\tid String primary\n}\ntype Named {\n\tid String primary\n}\n"
		)
		at := func(line, char int) string {
			return fmt.Sprintf(`,"params":{"textDocument":{"uri":"file:///a.yammm"},"position":{"line":%d,"character":%d}}`, line, char)
		}
		w := startWire(t, lsp.Config{Version: "1.0"})
		var got []message
		for _, body := range []string{
			request(1, "initialize"),
			notification("textDocument/didOpen", fmt.Sprintf(`,"params":{"textDocument":{"uri":"file:///a.yammm","languageId":"yammm","version":4,"text":%q}}`, text)),
			request(2, "textDocument/hover", at(7, 2)),
			request(3, "textDocument/definition", at(6, 18)),
			request(4, "textDocument/completion", at(6, 17)),
			request(5, "textDocument/documentSymbol", `,"params":{"textDocument":{"uri":"file:///a.yammm"}}`),
			request(6, "textDocument/formatting", `,"params":{"textDocument":{"uri":"file:///a.yammm"},"options":{"tabSize":4,"insertSpaces":false}}`),
			notification("textDocument/didOpen", fmt.Sprintf(`,"params":{"textDocument":{"uri":"file:///b.md","languageId":"markdown","version":7,"text":%q}}`, "```yammm\n"+twin+"```\n")),
			notification("textDocument/didChange", fmt.Sprintf(`,"params":{"textDocument":{"uri":"file:///a.yammm","version":5},"contentChanges":[{"text":%q}]}`, text+twin)),
			notification("textDocument/didChange", `,"params":{"textDocument":{"uri":"file:///a.yammm","version":6},"contentChanges":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"text":""}]}`),
			notification("textDocument/didClose", `,"params":{"textDocument":{"uri":"file:///b.md"}}`),
			notification("workspace/didChangeWatchedFiles", `,"params":{"changes":[{"uri":"file:///c.yammm","type":2}]}`),
		} {
			got = append(got, w.exchange(t, body)...)
			settle()
			got = append(got, w.exchange(t)...)
		}
		yammmtest.GoldenJSON(t, "session", got)
		assert.Contains(t, w.log.String(), "msg=\"watched file changed\" component=server uri=file:///c.yammm type=2")
	})
}

func TestRun_TheSessionsEnd(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		send string // what the client writes after initialize
		want error
	}{
		"shutdown, then exit":              {frame(request(2, "shutdown")) + frame(notification("exit")), nil},
		"exit alone":                       {frame(notification("exit")), lsp.ErrExitWithoutShutdown},
		"the input's end":                  {"", nil},
		"the input's end inside a message": {"Content-Length: 5\r\n\r\n", io.ErrUnexpectedEOF},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWire(t, lsp.Config{})
				assert.Equal(t, []string{"1 0"}, w.codes(t, request(1, "initialize")))
				_, err := io.WriteString(w.input, tt.send)
				require.NoError(t, err)
				if !strings.Contains(tt.send, "exit") {
					require.NoError(t, w.input.Close())
				}
				require.ErrorIs(t, w.end(t), tt.want)
				if strings.Contains(tt.send, "shutdown") {
					assert.Equal(t, []string{"2 0"}, w.codes(t))
				}
				if tt.want == nil {
					assert.NotContains(t, w.log.String(), "level=WARN")
				}
			})
		})
	}
}

func TestRun_AnExitBeforeInitialize(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := start(t, lsp.Config{})
		require.NoError(t, s.conn.Send([]byte(notification("exit"))))
		assert.ErrorIs(t, s.end(t), lsp.ErrExitWithoutShutdown)
	})
}

func frame(body string) string {
	return fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
}

func TestRun_AFramingFaultEndsTheSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWire(t, lsp.Config{})
		// Another charset is the message's fault alone.
		body := request(1, "initialize")
		_, err := fmt.Fprintf(w.input, "Content-Type: application/vscode-jsonrpc; charset=latin1\r\n%s", frame(body))
		require.NoError(t, err)
		assert.Equal(t, []string{"1 -32600"}, w.codes(t))
		assert.Equal(t, []string{"1 0"}, w.codes(t, body))

		_, err = io.WriteString(w.input, "no header\r\n\r\n")
		require.NoError(t, err)
		require.ErrorContains(t, w.end(t), `header line "no header" is no field`)
		assert.Contains(t, w.log.String(), "level=ERROR msg=\"the input's framing ended the session\"")
	})
}

// A client that takes no output holds the write under way, and jrpc2's end with it.
func TestRun_AClientThatTakesNoOutputIsLeftAfterFiveSeconds(t *testing.T) {
	t.Parallel()
	for last, want := range map[string]string{"": "", "no header\r\n\r\n": `header line "no header" is no field`} {
		synctest.Test(t, func(t *testing.T) {
			s := start(t, lsp.Config{})
			// The request outlasts jrpc2's return to its queue. A return that finds the lock held by the answer's
			// write blocks on the lock, and the bubble's clock stops.
			s.Handle("test/slow", func(context.Context, *jrpc2.Request) (any, error) {
				time.Sleep(time.Second)
				return "done", nil
			})
			require.NoError(t, s.conn.Send([]byte(request(1, "initialize"))))
			_, err := s.conn.Recv()
			require.NoError(t, err)
			require.NoError(t, s.conn.Send([]byte(request(2, "test/slow"))))
			time.Sleep(time.Second)
			synctest.Wait()
			_, err = io.WriteString(s.input, last)
			require.NoError(t, err)
			require.NoError(t, s.input.Close())
			began := time.Now()
			if err := <-s.ended; want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, want)
			}
			assert.Equal(t, 5*time.Second, time.Since(began))
			assert.Contains(t, s.log.String(), "the client did not take the server's output within the bound")
		})
	}
}

func TestClose(t *testing.T) {
	t.Parallel()
	t.Run("before the run", func(t *testing.T) {
		t.Parallel()
		server, _ := newServer(t, lsp.Config{})
		const uri = "file:///a.yammm"
		server.Workspace().OpenDocument(uri, 1, "schema \"a\"\n")
		server.Workspace().ChangeDocument(uri, 2, "schema \"b\"\n")
		require.NoError(t, server.Close())
		require.NoError(t, server.Close())
		assert.Empty(t, server.Workspace().ResolveAllUnits(t.Context(), uri), "an analysis started after the close")
		input := strings.NewReader(frame(request(1, "initialize")))
		unread := input.Len()
		for range 2 {
			require.NoError(t, server.Run(input, nil))
			assert.Equal(t, unread, input.Len())
		}
	})
	t.Run("beside the run", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			s := start(t, lsp.Config{})
			require.NoError(t, s.Close())
			assert.NoError(t, s.end(t))
		})
	})
	t.Run("with a request that runs", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			w := startWire(t, lsp.Config{})
			w.Handle("test/slow", func(context.Context, *jrpc2.Request) (any, error) {
				time.Sleep(time.Second)
				return "done", nil
			})
			assert.Equal(t, []string{"1 0"}, w.codes(t, request(1, "initialize")))
			assert.Empty(t, w.codes(t, request(2, "test/slow")))
			require.NoError(t, w.Close())
			// The read under way takes one more message, which is dropped.
			require.NoError(t, w.conn.Send([]byte(request(3, "textDocument/hover"))))
			assert.NoError(t, <-w.ended)
			assert.Equal(t, []string{"2 0"}, w.codes(t))
		})
	})
}

// The test replaces os.Stdin and os.Stdout, so it runs alone.
func TestRunStdio(t *testing.T) {
	fromClient, input, err := os.Pipe()
	require.NoError(t, err)
	output, toClient, err := os.Pipe()
	require.NoError(t, err)
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = fromClient, toClient
	t.Cleanup(func() {
		os.Stdin, os.Stdout = stdin, stdout
		// On Windows the close of a pipe's end can wait for a read or write under way, which the other end's
		// close ends.
		for _, f := range []*os.File{input, fromClient, output, toClient} {
			_ = f.Close()
		}
	})

	server, _ := newServer(t, lsp.Config{})
	ended := make(chan error, 1)
	go func() { ended <- server.RunStdio() }()
	conn := channel.LSP(output, input)
	require.NoError(t, conn.Send([]byte(request(1, "textDocument/hover"))))
	answer, err := conn.Recv()
	require.NoError(t, err)
	assert.Contains(t, string(answer), "-32002")

	// The input stays open, so Close alone ends the run.
	require.NoError(t, server.Close())
	assert.NoError(t, <-ended)
}

func TestInitialize(t *testing.T) {
	t.Parallel()
	const capabilities = `"textDocumentSync":{"openClose":true,"change":1},"completionProvider":{"triggerCharacters":["."," "]},` +
		`"hoverProvider":true,"definitionProvider":true,"documentSymbolProvider":true`
	for _, tt := range []struct{ name, params, formatting, log string }{
		{"a client that tells nothing", `{"capabilities":{}}`, `,"documentFormattingProvider":true`, `client_name=unknown root_uri=""`},
		{
			"a client that tells everything",
			`{"rootUri":"file:///a","clientInfo":{"name":"Editor","version":"1.2"},"capabilities":{"textDocument":{` +
				`"completion":{"completionItem":{"snippetSupport":true}},"hover":{"contentFormat":["plaintext","markdown"]},` +
				`"definition":{},"documentSymbol":{},"formatting":{"dynamicRegistration":true}}}}`,
			"", `client_name="Editor 1.2" root_uri=file:///a`,
		},
		{
			"a client with no version and no options",
			`{"clientInfo":{"name":"Editor"},"capabilities":{"textDocument":{"completion":{"completionItem":{}},"hover":{},"formatting":{}}}}`,
			`,"documentFormattingProvider":true`, `client_name=Editor root_uri=""`,
		},
		{
			"a client whose features have no options", `{"capabilities":{"textDocument":{"completion":{},"hover":{},"formatting":{}}}}`,
			`,"documentFormattingProvider":true`, `features="[completion hover formatting]"`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWire(t, lsp.Config{Version: "1.0"})
				got := w.exchange(t, request(1, "initialize", `,"params":`, tt.params))
				require.Len(t, got, 1)
				assert.JSONEq(t, `{"capabilities":{`+capabilities+tt.formatting+`},"serverInfo":{"name":"yammm","version":"1.0"}}`, string(got[0].Result))
				assert.Contains(t, w.log.String(), tt.log)
			})
		})
	}
}

func TestInitialize_LogsTheClientsFeatures(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWire(t, lsp.Config{})
		w.exchange(t, request(1, "initialize", `,"params":{"capabilities":{"textDocument":{`,
			`"completion":{"completionItem":{"snippetSupport":true}},"hover":{"contentFormat":["markdown"]},`,
			`"definition":{},"documentSymbol":{},"formatting":{}}}}`))
		assert.Contains(t, w.log.String(), `features="[completion snippets hover hover-markdown definition document-symbol formatting]"`)
		w.exchange(t, notification("$/setTrace", `,"params":{"value":"verbose"}`))
		assert.Contains(t, w.log.String(), "msg=setTrace component=server value=verbose")
	})
}

// A static capability covers every document the client sends, so formatting is registered for yammm documents
// when the client takes a registration. A request and the registration each have an ID of their own side.
func TestInitialized_RegistersFormatting(t *testing.T) {
	t.Parallel()
	const dynamic = `,"params":{"capabilities":{"textDocument":{"formatting":{"dynamicRegistration":true}}}}`
	register := func(t *testing.T, w *wire) (id string) {
		t.Helper()
		assert.Equal(t, []string{"1 0"}, w.codes(t, request(1, "initialize", dynamic)))
		got := w.exchange(t, notification("initialized"), request(2, "textDocument/hover"))
		require.Len(t, got, 2, "the hover waits for the registration's answer")
		registration := got[0]
		if registration.Method == "" {
			registration = got[1]
		}
		assert.Equal(t, "client/registerCapability", registration.Method)
		assert.JSONEq(t, `{"registrations":[{"id":"textDocument/formatting","method":"textDocument/formatting",`+
			`"registerOptions":{"documentSelector":[{"language":"yammm","scheme":"file"}]}}]}`, string(registration.Params))
		return string(registration.ID)
	}
	synctest.Test(t, func(t *testing.T) {
		w := startWire(t, lsp.Config{})
		id := register(t, w)
		assert.Equal(t, []string{id + " -32600"}, w.codes(t, request(id, "textDocument/hover", `,"params":"x"`)))
		assert.Empty(t, w.codes(t, `{"jsonrpc":"2.0","id":`+id+`,"result":null}`))
		assert.Equal(t, []string{id + " 0"}, w.codes(t, request(id, "textDocument/hover")))
		assert.NotContains(t, w.log.String(), "formatting was not registered")
	})
	synctest.Test(t, func(t *testing.T) {
		w := startWire(t, lsp.Config{})
		id := register(t, w)
		assert.Empty(t, w.codes(t, `{"jsonrpc":"2.0","id":`+id+`,"error":{"code":-32601,"message":"no"}}`))
		assert.Contains(t, w.log.String(), "level=WARN msg=\"formatting was not registered\"")
	})
}

func cancel(id int) string {
	return notification("$/cancelRequest", fmt.Sprintf(`,"params":{"id":%d}`, id))
}

func TestRun_ACancelledRequest(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWire(t, lsp.Config{})
		var ran atomic.Int32
		w.Handle("test/wait", func(ctx context.Context, _ *jrpc2.Request) (any, error) {
			ran.Add(1)
			<-ctx.Done()
			return nil, ctx.Err()
		})
		release := make(chan struct{})
		w.Handle("test/hold", func(context.Context, *jrpc2.Request) (any, error) {
			<-release
			return "done", nil
		})
		w.Handle("test/finish", func(ctx context.Context, _ *jrpc2.Request) (any, error) {
			<-ctx.Done()
			return "done", nil
		})
		assert.Equal(t, []string{"1 0"}, w.codes(t, request(1, "initialize")))
		assert.Empty(t, w.codes(t, request(4, "test/finish")))
		assert.Equal(t, []string{"4 -32800"}, w.codes(t, cancel(4)))
		assert.Empty(t, w.codes(t, request(2, "test/wait"), request(3, "test/wait")))
		assert.Equal(t, []string{"2 -32800"}, w.codes(t, cancel(2)))
		assert.Equal(t, []string{"3 -32800"}, w.codes(t, cancel(3)))
		assert.EqualValues(t, 2, ran.Load())

		// jrpc2 starts nothing while a notification's handler runs.
		assert.Empty(t, w.codes(t, notification("test/hold"), request(2, "test/wait"), cancel(2)))
		close(release)
		assert.Equal(t, []string{"2 -32800"}, w.codes(t))
		assert.EqualValues(t, 2, ran.Load(), "the request ran after its cancel")
		assert.Equal(t, []string{"2 0"}, w.codes(t, request(2, "textDocument/hover")))
	})
}

func TestRun_AHandlerThatPanicsEndsTheSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWire(t, lsp.Config{})
		w.Handle("test/panic", func(context.Context, *jrpc2.Request) (any, error) { panic("boom") })
		assert.Equal(t, []string{"1 0"}, w.codes(t, request(1, "initialize")))
		assert.Equal(t, []string{"2 -32603"}, w.codes(t, request(2, "test/panic")))
		require.ErrorContains(t, w.end(t), "a request handler panicked")
		assert.Regexp(t, `panic=boom stack=.*server_test\.go`, w.log.String())
	})
}

func TestRun_LogsEachCall(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWire(t, lsp.Config{})
		w.exchange(t, request(1, "initialize"))
		for method, tt := range map[string]struct {
			takes time.Duration
			err   error
			level string
		}{
			"test/fast":      {500 * time.Millisecond, nil, "DEBUG"},
			"test/slow":      {501 * time.Millisecond, nil, "WARN"},
			"test/fails":     {0, assert.AnError, "WARN"},
			"test/cancelled": {time.Second, context.Canceled, "DEBUG"},
		} {
			w.Handle(method, func(context.Context, *jrpc2.Request) (any, error) {
				time.Sleep(tt.takes)
				return nil, tt.err
			})
			w.exchange(t, request(2, method))
			time.Sleep(tt.takes)
			w.exchange(t)
			assert.Contains(t, w.log.String(), fmt.Sprintf("level=%s msg=\"request completed\" component=server method=%s elapsed=%s", tt.level, method, tt.takes))
		}
	})
}

// The root is absolute, and each analysis judges it.
func TestConfig_ApplyDefaults(t *testing.T) {
	t.Parallel()
	wd, err := os.Getwd()
	require.NoError(t, err)
	missing := filepath.Join(wd, "server.go", "missing")
	for root, want := range map[string]string{"": "", "lib": filepath.Join(wd, "lib"), missing: missing} {
		cfg := lsp.Config{ModuleRoot: root}
		cfg.ApplyDefaults()
		assert.Equal(t, lsp.Config{ModuleRoot: want, Version: "dev"}, cfg)
	}
	cfg := lsp.Config{Version: "1.0"}
	cfg.ApplyDefaults()
	assert.Equal(t, "1.0", cfg.Version)
}

func TestNewServer_ServesItsConfiguration(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, "lib.yammm"), []byte("schema \"lib\"\n"), 0o600))
		e := startEditor(t, lsp.Config{ModuleRoot: root, DebounceDelay: time.Hour})
		uri := lsputil.PathToURI(filepath.Join(root, "sub", "main.yammm"))
		e.open(t, uri, "yammm", "schema \"main\"\nimport \"lib\" as lib\n")
		assert.Empty(t, e.messages(uri))

		e.change(t, uri, 2, protocol.ContentChange{Text: "schema"})
		assert.Empty(t, e.messages(uri), "an analysis before its delay")
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.NotEmpty(t, e.messages(uri))
	})
	server := lsp.NewServer(nil, lsp.Config{})
	assert.NoError(t, server.Close())
}

// With no yammm.mod above it, a document's root is its own directory, as on the command line.
func TestInitialize_AWorkspaceFolderIsNoModuleRoot(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	synctest.Test(t, func(t *testing.T) {
		folder := t.TempDir()
		for path, text := range map[string]string{"lib.yammm": "schema \"lib\"\n", "sub/main.yammm": "schema \"main\"\nimport \"lib\" as lib\n"} {
			path = filepath.Join(folder, path)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
			require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		}
		path := filepath.Join(folder, "sub", "main.yammm")
		text, err := os.ReadFile(path)
		require.NoError(t, err)
		e := startEditor(t, lsp.Config{}, folder)
		e.open(t, lsputil.PathToURI(path), "yammm", string(text))
		assert.Len(t, e.messages(lsputil.PathToURI(path)), 1)
	})
}

// A position counts UTF-16 units in the text the client holds, which for a file on disk has no leading byte
// order mark. An é is one unit and a 😀 two.
func TestPositions_CountTheTextTheClientHolds(t *testing.T) {
	t.Parallel()
	const (
		mark  = "\xef\xbb\xbf"
		entry = "schema \"entry\"\nimport \"./dep\" as d\ntype L extends d.Region {}\ntype M extends d.City {}\n"
		sound = "schema \"dep\" /* é😀 */ type Region {\n\tid String primary\n}\n/* 😀 */ type City {\n\tid String primary\n}\n"
		// Each type names a type that does not exist.
		faulty = "schema \"dep\" /* é😀 */ type Region { id Missing primary }\n/* 😀 */ type City { id Absent primary }\n"
	)
	for name, c := range map[string]struct {
		onDisk, sent string // what each text begins with
		open         bool
	}{
		"a file on disk":               {},
		"a marked file on disk":        {onDisk: mark},
		"an open file":                 {open: true},
		"a marked file, open":          {onDisk: mark, open: true},
		"a marked file, sent as it is": {onDisk: mark, open: true, sent: mark},
	} {
		// The client counts a mark it holds, on the first line alone.
		shift := uint32(len(c.sent) / len(mark))
		at := func(line, start, end uint32) protocol.Range {
			if line == 0 {
				start, end = start+shift, end+shift
			}
			return protocol.Range{Start: protocol.Position{Line: line, Character: start}, End: protocol.Position{Line: line, Character: end}}
		}
		// begin opens dep, when c says so, and then entry, through a linked directory.
		begin := func(t *testing.T, dep string) (e *editor, entryURI, depURI string) {
			t.Helper()
			dir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(dir, "real"), 0o700))
			link := filepath.Join(dir, "link")
			if err := os.Symlink(filepath.Join(dir, "real"), link); err != nil {
				t.Skipf("no symbolic links: %v", err)
			}
			require.NoError(t, os.WriteFile(filepath.Join(link, "dep.yammm"), []byte(c.onDisk+dep), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(link, "entry.yammm"), []byte(entry), 0o600))
			entryURI, depURI = lsputil.PathToURI(filepath.Join(link, "entry.yammm")), lsputil.PathToURI(filepath.Join(link, "dep.yammm"))
			e = startEditor(t, lsp.Config{})
			if c.open {
				e.open(t, depURI, "yammm", c.sent+dep)
			}
			e.open(t, entryURI, "yammm", entry)
			return e, entryURI, depURI
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				e, entryURI, depURI := begin(t, sound)
				for from, want := range map[protocol.TextDocumentPositionParams]protocol.Range{
					position(entryURI, 1, 17): at(0, 0, 12),
					position(entryURI, 2, 18): at(0, 28, 34),
					position(entryURI, 3, 18): at(3, 14, 18),
				} {
					var loc *protocol.Location
					e.request(t, "textDocument/definition", from, &loc)
					require.NotNil(t, loc)
					assert.Equal(t, want, loc.Range)
				}
				if !c.open {
					return
				}
				var syms []protocol.DocumentSymbol
				e.request(t, "textDocument/documentSymbol", document(depURI), &syms)
				require.Len(t, syms, 1)
				assert.Equal(t, at(0, 28, 34), syms[0].Children[0].SelectionRange)
				var hover *protocol.Hover
				e.request(t, "textDocument/hover", position(depURI, 0, 29+shift), &hover)
				require.NotNil(t, hover)
				assert.Equal(t, at(0, 28, 34), *hover.Range)
			})
			synctest.Test(t, func(t *testing.T) {
				e, entryURI, _ := begin(t, faulty)
				var got []protocol.Range
				for _, uri := range e.URIs() {
					for _, d := range e.DiagnosticsFor(uri) {
						if uri != entryURI {
							got = append(got, d.Range)
						}
					}
				}
				assert.Equal(t, []protocol.Range{at(0, 40, 47), at(1, 24, 30)}, got)
			})
		})
	}
}
