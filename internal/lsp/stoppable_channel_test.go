package lsp

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/channel"
)

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// The framing reuses its buffer, and the read runs ahead of the caller, so the first
// frame must hold its bytes once the second is read.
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

// A read past an error would sit on an unread frame for the life of the process.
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

// A frame the read takes after stop reaches no Recv, and the read takes no other.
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

// A client that writes and never reads must not make the server hold its input
// without bound: the read stops once readAhead bytes wait for jrpc2.
func TestStoppableChannel_TheReadWaitsPastItsReadAhead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		initialize := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
		note := []byte(`{"jsonrpc":"2.0","method":"m","params":"` + strings.Repeat("x", 1<<20) + `"}`)
		want := int32(1)
		for held := len(initialize); held < readAhead; held += len(note) {
			want++
		}
		// Past the reads the test counts the input waits, then ends, so a read
		// with no bound fails on the count and the session still ends.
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
		// initialize is answered with a result, as the server's is, and the read goes on.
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

// callOf parses bits as the gate does and reports whether jrpc2 runs a handler
// for them.
func callOf(bits []byte) (*jrpc2.ParsedRequest, bool) {
	m, ok := parseOne(bits)
	if !ok || !isCall(m) {
		return nil, false
	}
	return m, true
}

// The gate takes a message as a call only when jrpc2 runs a handler for it.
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

// initialize's handler served with no session, as a test harness serves the mux,
// returns its error and touches no gate.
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
