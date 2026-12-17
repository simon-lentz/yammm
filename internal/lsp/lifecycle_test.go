package lsp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/creachadair/jrpc2"

	lsp "github.com/simon-lentz/yammm/internal/lsp"
)

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":null,"rootUri":null,"capabilities":{}}}`

// response is what these tests read of a message the server writes.
type response struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code int `json:"code"`
	} `json:"error"`
}

// startSession runs a server on pipes standing in for stdio. It returns the input's write end, a reader of
// the responses, and RunStdio's result.
func startSession(t *testing.T) (io.Writer, func(id string) response, <-chan error) {
	t.Helper()
	return startSessionLogging(t, slog.DiscardHandler)
}

func startSessionLogging(t *testing.T, log slog.Handler) (io.Writer, func(id string) response, <-chan error) {
	t.Helper()
	return startServer(t, lsp.NewServer(slog.New(log), lsp.Config{}))
}

func startServer(t *testing.T, server *lsp.Server) (io.Writer, func(id string) response, <-chan error) {
	t.Helper()
	input, output := stdioPipes(t)
	t.Cleanup(func() { _ = server.Close() })

	done := make(chan error, 1)
	go func() { done <- server.RunStdio() }()

	// A Windows pipe takes no deadline, and a closed write end bounds the read on every host.
	serverOutput := os.Stdout
	timer := time.AfterFunc(30*time.Second, func() { _ = serverOutput.Close() })
	t.Cleanup(func() { timer.Stop() })
	rd := bufio.NewReader(output)
	// The server answers in the order its handlers finish, so next keeps a response it reads before its turn.
	early := map[string]response{}
	next := func(id string) response {
		t.Helper()
		if r, ok := early[id]; ok {
			delete(early, id)
			return r
		}
		for {
			body, err := readFrame(rd)
			if err != nil {
				t.Fatalf("no response %s: %v", id, err)
			}
			var r response
			if err := json.Unmarshal(body, &r); err != nil {
				t.Fatalf("response %q: %v", body, err)
			}
			if r.Method != "" {
				continue
			}
			if string(r.ID) == id {
				return r
			}
			early[string(r.ID)] = r
		}
	}
	return input, next, done
}

func readFrame(rd *bufio.Reader) ([]byte, error) {
	length := -1
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if name, value, ok := strings.Cut(line, ":"); ok && strings.EqualFold(name, "Content-Length") {
			if length, err = strconv.Atoi(strings.TrimSpace(value)); err != nil {
				return nil, err
			}
		}
	}
	body := make([]byte, length)
	_, err := io.ReadFull(rd, body)
	return body, err
}

func errorCode(t *testing.T, r response) int {
	t.Helper()
	if r.Error == nil {
		t.Fatalf("response %s = %s, want an error", r.ID, r.Result)
	}
	return r.Error.Code
}

func TestServer_ARequestBeforeInitializeIsRefused(t *testing.T) {
	input, next, _ := startSession(t)
	writeMessage(t, input, `{"jsonrpc":"2.0","id":7,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///a.yammm"},"position":{"line":0,"character":0}}}`)
	if got := errorCode(t, next("7")); got != -32002 {
		t.Errorf("a request before initialize drew code %d, want -32002", got)
	}
}

func TestServer_ARequestAfterShutdownIsRefused(t *testing.T) {
	input, next, _ := startSession(t)
	writeMessage(t, input, initializeBody)
	next("1")
	writeMessage(t, input, `{"jsonrpc":"2.0","id":2,"method":"shutdown"}`)
	next("2")
	writeMessage(t, input, `{"jsonrpc":"2.0","id":3,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///a.yammm"},"position":{"line":0,"character":0}}}`)
	if got := errorCode(t, next("3")); got != -32600 {
		t.Errorf("a request after shutdown drew code %d, want -32600", got)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":4,"method":"shutdown"}`)
	if got := errorCode(t, next("4")); got != -32600 {
		t.Errorf("a second shutdown drew code %d, want -32600", got)
	}
}

func TestServer_InitializeIsTakenOnce(t *testing.T) {
	input, next, _ := startSession(t)
	writeMessage(t, input, initializeBody)
	if r := next("1"); r.Error != nil {
		t.Fatalf("the first initialize drew code %d", r.Error.Code)
	}
	writeMessage(t, input, strings.Replace(initializeBody, `"id":1`, `"id":2`, 1))
	if got := errorCode(t, next("2")); got != -32600 {
		t.Errorf("a second initialize drew code %d, want -32600", got)
	}
}

// jrpc2 answers the message, and the session stays as it was.
func TestServer_AMessageJrpc2RefusesMovesNoState(t *testing.T) {
	input, next, _ := startSession(t)
	writeMessage(t, input, `{"jsonrpc":"2.0","id":{"k":1},"method":"initialize","params":{}}`)
	if got := errorCode(t, next("null")); got != -32600 {
		t.Errorf("the initialize with an object ID drew code %d, want jrpc2's -32600", got)
	}
	// Each is answered before the next is sent, since jrpc2 answers in no fixed order.
	for id, body := range map[string]string{
		"5": `{"id":5,"method":"initialize","params":{}}`,
		"6": `{"jsonrpc":"2.0","id":6,"method":"initialize","params":{},"x":1}`,
		"7": `{"jsonrpc":"2.0","id":7,"method":"initialize","params":3}`,
	} {
		writeMessage(t, input, body)
		if got := errorCode(t, next(id)); got != -32600 {
			t.Errorf("the refused initialize %s drew code %d, want jrpc2's -32600", id, got)
		}
	}
	writeMessage(t, input, strings.Replace(initializeBody, `"id":1`, `"id":2`, 1))
	if r := next("2"); r.Error != nil {
		t.Fatalf("initialize after refused ones drew code %d, want its result", r.Error.Code)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":8,"method":"shutdown","x":1}`)
	if got := errorCode(t, next("8")); got != -32600 {
		t.Errorf("the refused shutdown drew code %d, want jrpc2's -32600", got)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":9,"method":"shutdown"}`)
	if r := next("9"); r.Error != nil {
		t.Errorf("shutdown after a refused one drew code %d, want its null result", r.Error.Code)
	}
}

// A message jrpc2 runs is judged by the session's rules whatever members it holds.
func TestServer_ARequestHoldingANullErrorMemberIsJudgedByTheSession(t *testing.T) {
	input, next, _ := startSession(t)
	writeMessage(t, input, `{"jsonrpc":"2.0","id":7,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///a.yammm"},"position":{"line":0,"character":0}},"error":null}`)
	if got := errorCode(t, next("7")); got != -32002 {
		t.Errorf("a request before initialize drew code %d, want -32002", got)
	}
	writeMessage(t, input, strings.Replace(initializeBody, `"id":1`, `"id":1,"error":null`, 1))
	if r := next("1"); r.Error != nil {
		t.Fatalf("initialize drew code %d, want its result", r.Error.Code)
	}
	writeMessage(t, input, strings.Replace(initializeBody, `"id":1`, `"id":2,"error":null`, 1))
	if got := errorCode(t, next("2")); got != -32600 {
		t.Errorf("a second initialize drew code %d, want -32600", got)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":3,"method":"shutdown","error":null}`)
	if r := next("3"); r.Error != nil {
		t.Fatalf("shutdown drew code %d, want its null result", r.Error.Code)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":4,"method":"shutdown"}`)
	if got := errorCode(t, next("4")); got != -32600 {
		t.Errorf("a request after shutdown drew code %d, want -32600", got)
	}
}

// jrpc2 answers ParseError when a member does not decode, and InvalidRequest otherwise. A null ID stands in
// for one it refused or never read.
func TestServer_AMessageJrpc2RefusesDrawsItsCode(t *testing.T) {
	input, next, _ := startSession(t)
	for _, tt := range []struct {
		body, id string
		code     int
	}{
		{`{"jsonrpc":2,"id":5,"method":"initialize"}`, "5", -32700},
		{`{"jsonrpc":"2.0","id":6,"method":5}`, "6", -32700},
		{`{"jsonrpc":"2.0","id":7,"method":"initialize","error":5}`, "7", -32700},
		{`5`, "null", -32700},
		{`{"jsonrpc":"2.0","id":8`, "null", -32700},
		{`{"jsonrpc":"1.0","id":9,"method":"initialize"}`, "9", -32600},
		{`{"jsonrpc":"2.0","id":10,"method":"initialize","result":null}`, "10", -32600},
		{`{"jsonrpc":"2.0","id":true,"method":"initialize"}`, "null", -32600},
		{`null`, "null", -32600},
		{`{"jsonrpc":null,"id":11,"method":"initialize"}`, "11", -32600},
		{`{"jsonrpc":"2.0","id":12,"method":null}`, "12", -32600},
		{`{"jsonrpc":"2.0","id":13}`, "13", -32600},
		{`{"jsonrpc":"2.0","id":14,"result":null}`, "14", -32600},
		{`[{"jsonrpc":"2.0","id":15`, "null", -32700},
		{` [5,`, "null", -32700},
	} {
		writeMessage(t, input, tt.body)
		if got := errorCode(t, next(tt.id)); got != tt.code {
			t.Errorf("%s drew code %d, want %d", tt.body, got, tt.code)
		}
	}
	writeMessage(t, input, initializeBody)
	if r := next("1"); r.Error != nil {
		t.Errorf("initialize after the refused messages drew code %d, want its result", r.Error.Code)
	}
}

func TestServer_AnInitializeAnsweredWithAnErrorMayBeSentAgain(t *testing.T) {
	input, next, _ := startSession(t)
	writeMessage(t, input, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":5}}`)
	if got := errorCode(t, next("1")); got != -32602 {
		t.Errorf("an initialize whose parameters do not decode drew code %d, want -32602", got)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":2,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///a.yammm"},"position":{"line":0,"character":0}}}`)
	if got := errorCode(t, next("2")); got != -32002 {
		t.Errorf("a request after the failed initialize drew code %d, want -32002", got)
	}
	writeMessage(t, input, strings.Replace(initializeBody, `"id":1`, `"id":3`, 1))
	if r := next("3"); r.Error != nil {
		t.Fatalf("initialize after a failed one drew code %d, want its result", r.Error.Code)
	}
	writeMessage(t, input, strings.Replace(initializeBody, `"id":1`, `"id":4`, 1))
	if got := errorCode(t, next("4")); got != -32600 {
		t.Errorf("a second successful initialize drew code %d, want -32600", got)
	}
}

// An unknown method, a reserved rpc. name and a request named exit have no handler.
func TestServer_AnIDAnsweredWithoutAHandlerMayBeUsedAgain(t *testing.T) {
	input, next, _ := startSession(t)
	writeMessage(t, input, initializeBody)
	next("1")
	for i, method := range []string{"no/such", "rpc.nope", "exit"} {
		id := strconv.Itoa(7 + i)
		writeMessage(t, input, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":%q}`, id, method))
		if got := errorCode(t, next(id)); got != -32601 {
			t.Errorf("%s drew code %d, want -32601", method, got)
		}
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":7,"method":"textDocument/documentSymbol","params":{"textDocument":{"uri":"file:///a.yammm"}}}`)
	if r := next("7"); r.Error != nil {
		t.Errorf("a request under the answered ID 7 drew code %d, want its result", r.Error.Code)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":8,"method":"shutdown"}`)
	if r := next("8"); r.Error != nil {
		t.Errorf("shutdown under the answered ID 8 drew code %d, want its null result", r.Error.Code)
	}
}

// The request sent with the first initialize is judged once that initialize has failed, so it draws -32002
// whatever the handler's timing.
func TestServer_AnInitializeRetriedUnderAnAnsweredIDIsTaken(t *testing.T) {
	input, next, _ := startSession(t)
	var batch strings.Builder
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":"x","capabilities":{}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"no/such"}`,
	} {
		fmt.Fprintf(&batch, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	if _, err := io.WriteString(input, batch.String()); err != nil {
		t.Fatal(err)
	}
	if got := errorCode(t, next("1")); got != -32602 {
		t.Errorf("an initialize whose parameters do not decode drew code %d, want -32602", got)
	}
	if got := errorCode(t, next("9")); got != -32002 {
		t.Errorf("no/such, sent with a failing initialize, drew code %d, want -32002", got)
	}
	writeMessage(t, input, strings.Replace(initializeBody, `"id":1`, `"id":9`, 1))
	if r := next("9"); r.Error != nil {
		t.Fatalf("initialize under the answered ID 9 drew code %d, want its result", r.Error.Code)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":10,"method":"shutdown"}`)
	if r := next("10"); r.Error != nil {
		t.Errorf("shutdown after the retried initialize drew code %d, want its null result", r.Error.Code)
	}
}

func TestServer_AMessagePipelinedUnderInitializesIDIsJudgedAfterItsAnswer(t *testing.T) {
	failing := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":"x","capabilities":{}}}`
	for _, tt := range []struct {
		name          string
		first, second string
		want          [2]int // each answer's code, 0 for a result
	}{
		{"a request", initializeBody, `{"jsonrpc":"2.0","id":1,"method":"no/such"}`, [2]int{0, -32601}},
		{"a second initialize", initializeBody, initializeBody, [2]int{0, -32600}},
		{"an initialize after a failed one", failing, initializeBody, [2]int{-32602, 0}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input, next, _ := startSession(t)
			var batch strings.Builder
			for _, body := range []string{tt.first, tt.second} {
				fmt.Fprintf(&batch, "Content-Length: %d\r\n\r\n%s", len(body), body)
			}
			if _, err := io.WriteString(input, batch.String()); err != nil {
				t.Fatal(err)
			}
			for i, want := range tt.want {
				got := 0
				if r := next("1"); r.Error != nil {
					got = r.Error.Code
				}
				if got != want {
					t.Errorf("answer %d under ID 1 drew code %d, want %d", i+1, got, want)
				}
			}
		})
	}
}

// A refused message read before initialize can be answered first. The session must still end initializing at
// initialize's own answer.
func TestServer_ARefusedMessageAnsweredFirstLeavesInitializeToEndInitializing(t *testing.T) {
	for _, first := range []string{
		`{"jsonrpc":"2.0","id":7,"result":null}`,
		`{"jsonrpc":"2.0","id":7,"method":"no/such","params":1}`,
		`{"jsonrpc":"1.0","id":7,"method":"no/such"}`,
	} {
		t.Run(first, func(t *testing.T) {
			input, next, _ := startSession(t)
			var batch strings.Builder
			for _, body := range []string{
				first,
				initializeBody,
				`{"jsonrpc":"2.0","id":2,"method":"no/such"}`,
				`{"jsonrpc":"2.0","id":3,"method":"initialize","params":{"processId":null,"rootUri":null,"capabilities":{}}}`,
			} {
				fmt.Fprintf(&batch, "Content-Length: %d\r\n\r\n%s", len(body), body)
			}
			if _, err := io.WriteString(input, batch.String()); err != nil {
				t.Fatal(err)
			}
			if r := next("1"); r.Error != nil {
				t.Fatalf("initialize drew code %d, want its result", r.Error.Code)
			}
			for id, want := range map[string]int{"2": -32601, "3": -32600} {
				got := 0
				if r := next(id); r.Error != nil {
					got = r.Error.Code
				}
				if got != want {
					t.Errorf("the message under ID %s drew code %d, want %d", id, got, want)
				}
			}
		})
	}
}

// completedRequests sends the method of each call the server logs as completed.
type completedRequests chan string

func (completedRequests) Enabled(context.Context, slog.Level) bool { return true }

func (c completedRequests) Handle(_ context.Context, r slog.Record) error {
	if r.Message != "request completed" {
		return nil
	}
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "method" {
			select {
			case c <- a.Value.String():
			default:
			}
		}
		return true
	})
	return nil
}

func (c completedRequests) WithAttrs([]slog.Attr) slog.Handler { return c }

func (c completedRequests) WithGroup(string) slog.Handler { return c }

// jrpc2 runs a notification before any later message, so every call that ran is logged by the last answer.
func TestServer_ALifecycleNotificationRunsNoHandler(t *testing.T) {
	completed := make(completedRequests, 16)
	input, next, _ := startSessionLogging(t, completed)
	initializeNotification := `{"jsonrpc":"2.0","method":"initialize","params":{"processId":null,"rootUri":null,"capabilities":{}}}`
	shutdownNotification := `{"jsonrpc":"2.0","method":"shutdown"}`
	writeMessage(t, input, initializeNotification)
	writeMessage(t, input, shutdownNotification)
	writeMessage(t, input, initializeBody)
	if r := next("1"); r.Error != nil {
		t.Fatalf("initialize drew code %d, want its result", r.Error.Code)
	}
	writeMessage(t, input, initializeNotification)
	writeMessage(t, input, shutdownNotification)
	writeMessage(t, input, `{"jsonrpc":"2.0","id":2,"method":"shutdown"}`)
	if r := next("2"); r.Error != nil {
		t.Fatalf("shutdown drew code %d, want its null result", r.Error.Code)
	}
	writeMessage(t, input, initializeNotification)
	writeMessage(t, input, shutdownNotification)
	writeMessage(t, input, `{"jsonrpc":"2.0","id":3,"method":"textDocument/hover"}`)
	if got := errorCode(t, next("3")); got != -32600 {
		t.Errorf("a request after shutdown drew code %d, want -32600", got)
	}
	var ran []string
	for len(completed) > 0 {
		ran = append(ran, <-completed)
	}
	if want := []string{"initialize", "shutdown"}; !slices.Equal(ran, want) {
		t.Errorf("the server ran %q, want %q", ran, want)
	}
}

// exit arrives before shutdown's handler runs.
func TestServer_ExitRightAfterShutdownStillAnswersShutdown(t *testing.T) {
	input, next, done := startSession(t)
	writeMessage(t, input, initializeBody)
	next("1")
	var batch strings.Builder
	for _, body := range []string{`{"jsonrpc":"2.0","id":2,"method":"shutdown"}`, `{"jsonrpc":"2.0","method":"exit"}`} {
		fmt.Fprintf(&batch, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	if _, err := io.WriteString(input, batch.String()); err != nil {
		t.Fatal(err)
	}
	if r := next("2"); r.Error != nil {
		t.Errorf("shutdown drew code %d, want its null result", r.Error.Code)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("RunStdio after shutdown and exit = %v, want nil", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("RunStdio did not return after exit")
	}
}

// The protocol lets a Content-Type leave out its charset, and asks that utf8 be read as utf-8.
func TestServer_AContentTypeTheProtocolAllowsIsRead(t *testing.T) {
	for _, header := range []string{
		"application/vscode-jsonrpc",
		"application/vscode-jsonrpc; charset=utf8",
		"application/vscode-jsonrpc;charset=UTF-8",
		`application/vscode-jsonrpc; charset="utf-8"`,
	} {
		t.Run(header, func(t *testing.T) {
			input, next, _ := startSession(t)
			if _, err := fmt.Fprintf(input, "Content-Type: %s\r\nContent-Length: %d\r\n\r\n%s", header, len(initializeBody), initializeBody); err != nil {
				t.Fatal(err)
			}
			if r := next("1"); r.Error != nil {
				t.Errorf("initialize under %q drew code %d, want its result", header, r.Error.Code)
			}
		})
	}
}

func TestServer_ACharsetOtherThanUTF8IsRefusedAndTheSessionGoesOn(t *testing.T) {
	input, next, _ := startSession(t)
	if _, err := fmt.Fprintf(input, "Content-Type: application/vscode-jsonrpc; charset=latin1\r\nContent-Length: %d\r\n\r\n%s", len(initializeBody), initializeBody); err != nil {
		t.Fatal(err)
	}
	if got := errorCode(t, next("1")); got != -32600 {
		t.Errorf("a latin1 message drew code %d, want -32600", got)
	}
	writeMessage(t, input, strings.Replace(initializeBody, `"id":1`, `"id":2`, 1))
	if r := next("2"); r.Error != nil {
		t.Errorf("the next initialize drew code %d, want its result", r.Error.Code)
	}
}

type warnCounter struct{ n atomic.Int64 }

func (h *warnCounter) Enabled(context.Context, slog.Level) bool { return true }

func (h *warnCounter) Handle(_ context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		h.n.Add(1)
	}
	return nil
}

func (h *warnCounter) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *warnCounter) WithGroup(string) slog.Handler      { return h }

// Only the drain's bound warns. The drain races jrpc2's own end, so the session runs many times.
func TestServer_ASessionReadToItsEndLogsNoWarning(t *testing.T) {
	for range 25 {
		input, output := stdioPipes(t)
		logs := &warnCounter{}
		server := lsp.NewServer(slog.New(logs), lsp.Config{})
		done := make(chan error, 1)
		go func() { done <- server.RunStdio() }()
		go func() { _, _ = io.Copy(io.Discard, output) }()
		writeMessage(t, input, initializeBody)
		writeMessage(t, input, `{"jsonrpc":"2.0","id":2,"method":"shutdown"}`)
		writeMessage(t, input, `{"jsonrpc":"2.0","method":"exit"}`)
		awaitRunStdio(t, done)
		_ = server.Close()
		if n := logs.n.Load(); n != 0 {
			t.Fatalf("a session read to its end logged %d warnings", n)
		}
	}
}

// A $/cancelRequest cancels the running handler, which is answered RequestCancelled, and the session goes on.
func TestServer_ACancelledRequestIsAnsweredRequestCancelled(t *testing.T) {
	server := lsp.NewServer(slog.New(slog.DiscardHandler), lsp.Config{})
	started := make(chan struct{})
	server.Handle("test/wait", func(ctx context.Context, _ *jrpc2.Request) (any, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	input, next, _ := startServer(t, server)
	writeMessage(t, input, initializeBody)
	next("1")
	writeMessage(t, input, `{"jsonrpc":"2.0","id":2,"method":"test/wait"}`)
	<-started
	writeMessage(t, input, `{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":2}}`)
	if code := errorCode(t, next("2")); code != -32800 {
		t.Errorf("the cancelled request drew code %d, want -32800", code)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":3,"method":"shutdown"}`)
	if r := next("3"); r.Error != nil {
		t.Errorf("shutdown after the cancel drew code %d", r.Error.Code)
	}
}

// A handler that panics is answered InternalError, and the session ends with an error, since the panic may have
// left the server's state or locks broken.
func TestServer_AHandlerThatPanicsIsAnsweredAndEndsTheSession(t *testing.T) {
	server := lsp.NewServer(slog.New(slog.DiscardHandler), lsp.Config{})
	server.Handle("test/panic", func(context.Context, *jrpc2.Request) (any, error) { panic("boom") })
	input, next, done := startServer(t, server)
	writeMessage(t, input, initializeBody)
	next("1")
	writeMessage(t, input, `{"jsonrpc":"2.0","id":2,"method":"test/panic"}`)
	if code := errorCode(t, next("2")); code != -32603 {
		t.Errorf("the panic drew code %d, want -32603", code)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Error("RunStdio after a panic = nil, want an error")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("RunStdio did not return after a panic")
	}
}

// A request jrpc2 holds behind a running notification and the client cancels never runs, and is answered
// RequestCancelled. Its ID is free again once answered.
func TestServer_ACancelledRequestThatHasNotStartedNeverRuns(t *testing.T) {
	server := lsp.NewServer(slog.New(slog.DiscardHandler), lsp.Config{})
	release := make(chan struct{})
	server.Handle("test/hold", func(context.Context, *jrpc2.Request) (any, error) {
		<-release
		return "released", nil
	})
	var ran atomic.Int32
	server.Handle("test/work", func(context.Context, *jrpc2.Request) (any, error) {
		ran.Add(1)
		return "ran", nil
	})
	input, next, _ := startServer(t, server)
	writeMessage(t, input, initializeBody)
	next("1")
	writeMessage(t, input, `{"jsonrpc":"2.0","method":"test/hold"}`)
	writeMessage(t, input, `{"jsonrpc":"2.0","id":2,"method":"test/work"}`)
	writeMessage(t, input, `{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":2}}`)
	// The gate answers a second initialize itself, so its answer shows the cancel before it was read.
	writeMessage(t, input, `{"jsonrpc":"2.0","id":9,"method":"initialize","params":{"capabilities":{}}}`)
	next("9")
	close(release)

	if code := errorCode(t, next("2")); code != -32800 {
		t.Errorf("the cancelled request drew code %d, want -32800", code)
	}
	if n := ran.Load(); n != 0 {
		t.Errorf("the cancelled request's handler ran %d times", n)
	}
	writeMessage(t, input, `{"jsonrpc":"2.0","id":2,"method":"test/work"}`)
	if r := next("2"); r.Error != nil {
		t.Errorf("ID 2 used again drew code %d", r.Error.Code)
	}
}

func hoverBody(id string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///a.yammm"},"position":{"line":0,"character":0}}}`, id)
}

// formattingProvider returns the documentFormattingProvider of initialize's result, or "" when it has none.
func formattingProvider(t *testing.T, r response) string {
	t.Helper()
	var result struct {
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(r.Result, &result); err != nil {
		t.Fatalf("initialize's result %s: %v", r.Result, err)
	}
	return string(result.Capabilities["documentFormattingProvider"])
}

// A static capability covers every document the client sends, Markdown included.
func TestServer_FormattingIsOfferedForYammmDocumentsAlone(t *testing.T) {
	t.Run("without dynamic registration", func(t *testing.T) {
		input, next, _ := startSession(t)
		writeMessage(t, input, initializeBody)
		if got := formattingProvider(t, next("1")); got != "true" {
			t.Errorf("documentFormattingProvider = %q, want true", got)
		}
	})

	t.Run("with dynamic registration", func(t *testing.T) {
		write, read := dynamicSession(t)
		write(hoverBody("2"))

		// The hover is answered while the registration waits for the client.
		var reg response
		for hovered := false; reg.Method == "" || !hovered; {
			switch r := read(); {
			case r.Method == "client/registerCapability":
				reg = r
			case string(r.ID) == "2" && r.Error == nil:
				hovered = true
			default:
				t.Fatalf("the server wrote %s %s %+v, want the registration and the hover's answer", r.ID, r.Method, r.Error)
			}
		}
		const want = `{"registrations":[{"id":"textDocument/formatting","method":"textDocument/formatting",` +
			`"registerOptions":{"documentSelector":[{"language":"yammm","scheme":"file"}]}}]}`
		if string(reg.Params) != want {
			t.Errorf("registration = %s, want %s", reg.Params, want)
		}

		write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":null}`, reg.ID))
		write(hoverBody(string(reg.ID)))
		if r := read(); string(r.ID) != string(reg.ID) || r.Error != nil {
			t.Fatalf("a request under the registration's ID %s drew %s %+v, want its answer", reg.ID, r.ID, r.Error)
		}
		write(hoverBody("3"))
		if r := read(); string(r.ID) != "3" {
			t.Errorf("the server wrote %s %+v, want the answer to 3", r.ID, r.Error)
		}
	})

	t.Run("a malformed request under the registration's ID", func(t *testing.T) {
		write, read := dynamicSession(t)
		reg := read()
		if reg.Method != "client/registerCapability" {
			t.Fatalf("the server wrote %s %s, want the registration", reg.ID, reg.Method)
		}
		write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"textDocument/hover","params":"x"}`, reg.ID))
		if r := read(); string(r.ID) != string(reg.ID) || r.Error == nil {
			t.Fatalf("the malformed request drew %s %+v, want an error", r.ID, r.Error)
		}
		write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":null}`, reg.ID))
		write(hoverBody(string(reg.ID)))
		if r := read(); string(r.ID) != string(reg.ID) || r.Error != nil {
			t.Errorf("a request under the registration's ID %s drew %s %+v, want its answer", reg.ID, r.ID, r.Error)
		}
	})
}

// dynamicSession runs a server for a client that registers formatting dynamically, through initialized.
func dynamicSession(t *testing.T) (write func(string), read func() response) {
	t.Helper()
	input, output := stdioPipes(t)
	server := lsp.NewServer(slog.New(slog.DiscardHandler), lsp.Config{})
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.RunStdio() }()
	serverOutput := os.Stdout
	timer := time.AfterFunc(30*time.Second, func() { _ = serverOutput.Close() })
	t.Cleanup(func() { timer.Stop() })
	rd := bufio.NewReader(output)
	write = func(body string) { writeMessage(t, input, body) }
	read = func() response {
		t.Helper()
		body, err := readFrame(rd)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var r response
		if err := json.Unmarshal(body, &r); err != nil {
			t.Fatalf("message %q: %v", body, err)
		}
		return r
	}
	write(strings.Replace(initializeBody, `"capabilities":{}`,
		`"capabilities":{"textDocument":{"formatting":{"dynamicRegistration":true}}}`, 1))
	if got := formattingProvider(t, read()); got != "" {
		t.Errorf("documentFormattingProvider = %s, want none", got)
	}
	write(`{"jsonrpc":"2.0","method":"initialized","params":{}}`)
	return write, read
}
