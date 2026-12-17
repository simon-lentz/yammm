package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/channel"
	"github.com/creachadair/jrpc2/handler"
)

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// The framing reuses its buffer, and the read runs ahead of the caller.
func TestStoppableChannel_AFrameOutlivesTheNextRead(t *testing.T) {
	t.Parallel()
	input := "Content-Length: 5\r\n\r\nfirst" + "Content-Length: 6\r\n\r\nsecond"
	c := newStoppableChannel(newFraming(bytes.NewReader([]byte(input)), nopWriteCloser{io.Discard}), slog.New(slog.DiscardHandler))
	defer c.Close()

	first, err := c.Recv()
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != "first" || string(second) != "second" {
		t.Errorf("frames = %q, %q, want first, second", first, second)
	}
}

func TestStoppableChannel_StopEndsRecvWhileTheReadIsBlocked(t *testing.T) {
	t.Parallel()
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	c := newStoppableChannel(newFraming(r, nopWriteCloser{io.Discard}), slog.New(slog.DiscardHandler))

	c.stop()
	if _, err := c.Recv(); !errors.Is(err, io.EOF) {
		t.Errorf("Recv after stop = %v, want io.EOF", err)
	}
}

func TestStoppableChannel_AChannelErrorReachesRecv(t *testing.T) {
	t.Parallel()
	c := newStoppableChannel(newFraming(bytes.NewReader(nil), nopWriteCloser{io.Discard}), slog.New(slog.DiscardHandler))
	defer c.Close()
	if _, err := c.Recv(); !errors.Is(err, io.EOF) {
		t.Errorf("Recv = %v, want the channel's io.EOF", err)
	}
}

// scriptedChannel answers each Recv from answer, with the number of the call.
type scriptedChannel struct {
	channel.Channel
	recvs  atomic.Int32
	answer func(call int32) ([]byte, error)
}

func (c *scriptedChannel) Recv() ([]byte, error) {
	return c.answer(c.recvs.Add(1))
}

func (*scriptedChannel) Send([]byte) error { return nil }

func TestStoppableChannel_TheReadEndsAtTheChannelsError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		wrapped := &scriptedChannel{answer: func(int32) ([]byte, error) { return nil, errors.New("closed") }}
		c := newStoppableChannel(wrapped, slog.New(slog.DiscardHandler))
		defer c.stop()

		if _, err := c.Recv(); err == nil {
			t.Error("Recv = nil, want the channel's error")
		}
		synctest.Wait()
		if got := wrapped.recvs.Load(); got != 1 {
			t.Errorf("the channel took %d reads, want 1", got)
		}
	})
}

// The read takes no other frame either.
func TestStoppableChannel_StopDropsAFrameReadAfterIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		wrapped := &scriptedChannel{answer: func(int32) ([]byte, error) {
			<-release
			return []byte(`{"jsonrpc":"2.0","method":"initialized"}`), nil
		}}
		c := newStoppableChannel(wrapped, slog.New(slog.DiscardHandler))
		synctest.Wait()

		c.stop()
		close(release)
		synctest.Wait()
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after stop = %v, want io.EOF", err)
		}
		if got := wrapped.recvs.Load(); got != 1 {
			t.Errorf("the channel took %d reads, want 1", got)
		}
	})
}

// A client that writes and never reads must not make the server hold its input without bound.
func TestStoppableChannel_TheReadWaitsPastItsReadAhead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		initialize := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
		note := []byte(`{"jsonrpc":"2.0","method":"m","params":"` + strings.Repeat("x", 1<<20) + `"}`)
		want := int32(1)
		for held := len(initialize); held < readAhead; held += len(note) {
			want++
		}
		// The input ends after the counted reads, so a read with no bound fails on the count and the session
		// still ends.
		block := make(chan struct{})
		defer close(block)
		wrapped := &scriptedChannel{answer: func(call int32) ([]byte, error) {
			switch {
			case call == 1:
				return initialize, nil
			case call > want+4:
				<-block
				return nil, io.EOF
			}
			return note, nil
		}}
		c := newStoppableChannel(wrapped, slog.New(slog.DiscardHandler))
		synctest.Wait()
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		synctest.Wait()

		if got := wrapped.recvs.Load(); got != want {
			t.Fatalf("the channel took %d reads before the read waited, want %d", got, want)
		}
		for range 2 {
			if _, err := c.Recv(); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		if got := wrapped.recvs.Load(); got != want+1 {
			t.Errorf("after two Recvs the channel took %d reads, want %d", got, want+1)
		}

		// initialize is unanswered, so the session holds until its bound.
		c.stop()
		time.Sleep(drainWait)
	})
}

// callOf parses bits as the gate does and reports whether jrpc2 runs a handler for them.
func callOf(bits []byte) (*jrpc2.ParsedRequest, bool) {
	m, ok := parseOne(bits)
	if !ok || !isCall(m) {
		return nil, false
	}
	return m, true
}

func TestIsCall_TakesWhatJrpc2Dispatches(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		body   string
		method string
		id     string
		ok     bool
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"initialize"}`, "initialize", "1", true},
		{`{"jsonrpc":"2.0","id":"a","method":"m","params":[]}`, "m", `"a"`, true},
		{`{"jsonrpc":"2.0","id":-2,"method":"m","params":null}`, "m", "-2", true},
		{`{"jsonrpc":"2.0","id":null,"method":"exit"}`, "exit", "", true},
		{`{"jsonrpc":"2.0","method":"exit"}`, "exit", "", true},
		{`{"jsonrpc":"2.0","id":1,"method":"initialize","error":null}`, "initialize", "1", true},
		{`{"jsonrpc":"2.0","id":true,"method":"m"}`, "", "", false},
		{`{"jsonrpc":"2.0","id":{"k":1},"method":"m"}`, "", "", false},
		{`{"jsonrpc":"2.0","id":[1],"method":"m"}`, "", "", false},
		{`{"id":1,"method":"m"}`, "", "", false},
		{`{"jsonrpc":"1.0","id":1,"method":"m"}`, "", "", false},
		{`{"jsonrpc":2,"id":1,"method":"m"}`, "", "", false},
		{`{"jsonrpc":"2.0","id":1,"method":""}`, "", "", false},
		{`{"jsonrpc":"2.0","id":1,"method":7}`, "", "", false},
		{`{"jsonrpc":"2.0","id":1,"method":"m","params":3}`, "", "", false},
		{`{"jsonrpc":"2.0","id":1,"method":"m","x":1}`, "", "", false},
		{`{"jsonrpc":"2.0","ID":1,"Method":"m"}`, "", "", false},
		{`{"jsonrpc":"2.0","id":1,"method":"m","result":1}`, "", "", false},
		{`{"jsonrpc":"2.0","id":1,"method":"m","result":null}`, "", "", false},
		{`{"jsonrpc":"2.0","id":1,"method":"m","error":{"code":1,"message":"x"}}`, "", "", false},
		{`{"jsonrpc":"2.0","id":1,"result":1}`, "", "", false},
		{`[{"jsonrpc":"2.0","id":1,"method":"m"}]`, "", "", false},
		{`not json`, "", "", false},
	} {
		got, ok := callOf([]byte(row.body))
		if ok != row.ok || (ok && (got.Method != row.method || got.ID != row.id)) {
			var method, id string
			if got != nil {
				method, id = got.Method, got.ID
			}
			t.Errorf("callOf(%s) = %q %q %t, want %q %q %t", row.body, method, id, ok, row.method, row.id, row.ok)
		}
	}
}

// The rows follow jrpc2 v1.3.6's jmessage.parseJSON and isRequestOrNotification.
func TestIsResponse_ReadsAMessageAsJrpc2Does(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		body string
		want bool
	}{
		{`{"jsonrpc":"2.0","id":1,"result":null}`, true},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":1,"message":"m"}}`, true},
		{`{"jsonrpc":"2.0","id":1,"method":"x","error":5}`, true},
		{`{"jsonrpc":"2.0","id":1,"method":"x","error":{"code":"c","message":"m"}}`, true},
		{`{"jsonrpc":"2.0","id":1,"method":"x","error":"e"}`, true},
		{`{"jsonrpc":"2.0","id":1,"method":"x","error":[]}`, true},
		{`{"jsonrpc":"2.0","id":1,"method":"x","error":{}}`, true},
		{`{"jsonrpc":"2.0","id":1,"method":"x","result":null}`, true},
		{`{"jsonrpc":"2.0","id":1,"method":7}`, true},
		{`{"jsonrpc":"2.0","id":1,"method":""}`, true},
		{`{"jsonrpc":"2.0","id":1}`, true},
		{`{"jsonrpc":"2.0","id":1,"method":"x","error":null}`, false},
		{`{"jsonrpc":"2.0","id":1,"method":"x"}`, false},
		{`not json`, false},
	} {
		if got := isResponse([]byte(row.body)); got != row.want {
			t.Errorf("isResponse(%s) = %t, want %t", row.body, got, row.want)
		}
	}
}

// gateRun feeds the gate initialize, then answer once the server sent its call under ID 1, then a request
// under ID 1. It answers each request the gate forwards as jrpc2 would, and returns what the gate forwarded
// and the error responses it wrote, as "id code".
func gateRun(t *testing.T, answer []byte, answerErr error) (forwarded [][]byte, replies []string) {
	t.Helper()
	callSent := make(chan struct{})
	ch := &heldChannel{}
	ch.answer = func(call int32) ([]byte, error) {
		switch call {
		case 1:
			return requestBody(1, "initialize"), nil
		case 2:
			<-callSent
			return answer, answerErr
		case 3:
			return requestBody(1, "textDocument/hover"), nil
		}
		return nil, io.EOF
	}
	c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
	for {
		bits, err := c.Recv()
		if err != nil {
			break
		}
		forwarded = append(forwarded, bits)
		m, ok := callOf(bits)
		if !ok || m.ID == "" {
			continue
		}
		_ = c.Send(fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%s,"result":null}`, m.ID))
		if m.Method == "initialize" {
			_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"method":"client/registerCapability","params":{}}`))
			close(callSent)
		}
	}
	synctest.Wait()
	ch.mu.Lock()
	defer ch.mu.Unlock()
	for _, bits := range ch.sent {
		var r struct {
			ID    json.RawMessage `json:"id"`
			Error *jrpc2.Error    `json:"error"`
		}
		if json.Unmarshal(bits, &r) == nil && r.Error != nil {
			replies = append(replies, fmt.Sprint(string(r.ID), " ", r.Error.Code))
		}
	}
	return forwarded, replies
}

// jrpc2 hands such an answer to the server's call and writes nothing, so the gate holds no ID for it.
func TestStoppableChannel_AnAnswerWithAMalformedErrorEndsTheServersCall(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"x","error":5}`,
		`{"jsonrpc":"2.0","id":1,"method":"x","error":{"code":"c","message":"m"}}`,
	} {
		t.Run(answer, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				forwarded, replies := gateRun(t, []byte(answer), nil)
				want := [][]byte{requestBody(1, "initialize"), []byte(answer), requestBody(1, "textDocument/hover")}
				if !slices.EqualFunc(forwarded, want, bytes.Equal) {
					t.Errorf("jrpc2 received %q, want %q", forwarded, want)
				}
				if len(replies) != 0 {
					t.Errorf("the gate answered %v, want nothing", replies)
				}
			})
		})
	}
}

// The answer to the server's call in another charset fails the call, and is not answered.
func TestStoppableChannel_ACallsAnswerInAnotherCharsetFailsTheCall(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		charset := &charsetError{header: "application/vscode-jsonrpc; charset=utf-16"}
		forwarded, replies := gateRun(t, []byte(`{"jsonrpc":"2.0","id":1,"result":null}`), charset)
		if len(replies) != 0 {
			t.Errorf("the gate answered %v, want nothing", replies)
		}
		if len(forwarded) != 3 {
			t.Fatalf("jrpc2 received %q, want initialize, the call's failure and the request under its ID", forwarded)
		}
		var failure struct {
			ID    json.RawMessage `json:"id"`
			Error *jrpc2.Error    `json:"error"`
		}
		if err := json.Unmarshal(forwarded[1], &failure); err != nil || string(failure.ID) != "1" ||
			failure.Error == nil || failure.Error.Code != jrpc2.InvalidRequest || failure.Error.Message != charset.Error() {
			t.Errorf("jrpc2 received %s for the call's answer, want InvalidRequest under ID 1 with the refusal", forwarded[1])
		}
	})
}

// jrpc2 gives the failure to the call that waits for it.
func TestStoppableChannel_ACallsAnswerInAnotherCharsetReachesJrpc2sCallback(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		callSent, finish := make(chan struct{}), make(chan struct{})
		ch := &heldChannel{enter: sync.OnceFunc(func() { close(callSent) })}
		ch.answer = func(call int32) ([]byte, error) {
			if call == 1 {
				<-callSent
				return []byte(`{"jsonrpc":"2.0","id":1,"result":null}`), &charsetError{header: "application/vscode-jsonrpc; charset=utf-16"}
			}
			<-finish
			return nil, io.EOF
		}
		srv := jrpc2.NewServer(handler.Map{}, &jrpc2.ServerOptions{AllowPush: true}).Start(newStoppableChannel(ch, slog.New(slog.DiscardHandler)))
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		_, err := srv.Callback(ctx, "client/registerCapability", nil)
		close(finish)
		_ = srv.Wait()
		if code := jrpc2.ErrorCode(err); code != jrpc2.InvalidRequest {
			t.Errorf("the call ended with %v, want InvalidRequest", err)
		}
		if n := ch.sends(); n != 1 {
			t.Errorf("the server wrote %d messages, want its call alone", n)
		}
	})
}

// A test harness serves the mux with no session.
func TestServer_AFailedInitializeOutsideASessionReturnsItsError(t *testing.T) {
	t.Parallel()
	s := NewServer(slog.New(slog.DiscardHandler), Config{})
	reqs, err := jrpc2.ParseRequests([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":5}}`))
	if err != nil || len(reqs) != 1 {
		t.Fatalf("ParseRequests = %v, %v", reqs, err)
	}
	_, err = s.mux["initialize"](t.Context(), reqs[0].ToRequest())
	if code := jrpc2.ErrorCode(err); code != jrpc2.InvalidParams {
		t.Errorf("initialize with parameters that do not decode = %v, want InvalidParams", err)
	}
}
