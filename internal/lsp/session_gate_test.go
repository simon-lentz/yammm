package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/creachadair/jrpc2"
)

// heldChannel answers each Recv from answer, with the number of the call, and
// records each Send. With hold set, each Send waits for one value from hold.
type heldChannel struct {
	recvs  atomic.Int32
	answer func(call int32) ([]byte, error)
	hold   chan struct{}
	fail   bool
	enter  func() // called as each Send starts, when set

	mu   sync.Mutex
	sent [][]byte
}

func (c *heldChannel) Recv() ([]byte, error) { return c.answer(c.recvs.Add(1)) }

func (c *heldChannel) Send(b []byte) error {
	if c.enter != nil {
		c.enter()
	}
	if c.hold != nil {
		<-c.hold
	}
	c.mu.Lock()
	c.sent = append(c.sent, b)
	c.mu.Unlock()
	if c.fail {
		return errors.New("write failed")
	}
	return nil
}

func (*heldChannel) Close() error { return nil }

func (c *heldChannel) sends() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sent)
}

func isClosed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func requestBody(id int32, method string) []byte {
	return fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%d,"method":%q}`, id, method)
}

// While the gate's writer is held, the read stops once maxReplies refusals wait
// for it, and each write the writer finishes lets one more read go on.
func TestStoppableChannel_TheReadWaitsPastMaxReplies(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Past the reads the test counts the input waits, then ends, so a read
		// with no bound fails on the count and the session still ends.
		block := make(chan struct{})
		ch := &heldChannel{hold: make(chan struct{})}
		ch.answer = func(call int32) ([]byte, error) {
			if call > 2*maxReplies {
				<-block
				return nil, io.EOF
			}
			return requestBody(call, "textDocument/hover"), nil
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		defer func() {
			close(block)
			close(ch.hold)
			time.Sleep(drainWait)
		}()
		synctest.Wait()

		// The writer holds the first refusal in its write.
		if got, want := ch.recvs.Load(), int32(maxReplies+1); got != want {
			t.Fatalf("the channel took %d reads while the writer was held, want %d", got, want)
		}
		for range 10 {
			ch.hold <- struct{}{}
		}
		synctest.Wait()
		if got, want := ch.recvs.Load(), int32(maxReplies+11); got != want {
			t.Errorf("after ten writes the channel took %d reads, want %d", got, want)
		}
		c.stop()
	})
}

// A request the read takes after stop draws no reply, while the session still
// owes an answer.
func TestStoppableChannel_ARequestReadAfterStopDrawsNoReply(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		block, release := make(chan struct{}), make(chan struct{})
		defer close(block)
		ch := &heldChannel{}
		ch.answer = func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(1, "initialize"), nil
			case 2:
				<-release
				return requestBody(2, "initialize"), nil
			}
			<-block
			return nil, io.EOF
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		c.stop()
		close(release)
		synctest.Wait()
		if got := ch.sends(); got != 0 {
			t.Errorf("a request read after stop drew %d replies, want none", got)
		}
		if err := c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after the owed answer = %v, want io.EOF", err)
		}
	})
}

// stop drops what jrpc2 has not taken.
func TestStoppableChannel_StopDropsWhatJrpc2HasNotTaken(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		ch := &heldChannel{}
		ch.answer = func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(1, "initialize"), nil
			case 2:
				return []byte(`{"jsonrpc":"2.0","method":"initialized"}`), nil
			}
			<-block
			return nil, io.EOF
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		synctest.Wait()
		c.stop()
		if bits, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("the first Recv after stop = %q, %v; want io.EOF", bits, err)
		}
	})
}

// The session is done only once every refusal it queued is written, and a
// write the writer is inside holds it too.
func TestStoppableChannel_TheSessionIsDoneOnceItsRefusalsAreWritten(t *testing.T) {
	t.Parallel()
	for _, n := range []int32{1, 2} {
		t.Run(fmt.Sprint(n, " refusals"), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ch := &heldChannel{hold: make(chan struct{})}
				ch.answer = func(call int32) ([]byte, error) {
					if call <= n {
						return requestBody(call, "textDocument/hover"), nil
					}
					return nil, io.EOF
				}
				c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
				for i := range n {
					synctest.Wait()
					if isClosed(c.done) {
						t.Fatalf("the session was done with %d of %d refusals written", i, n)
					}
					ch.hold <- struct{}{}
				}
				synctest.Wait()
				if !isClosed(c.done) {
					t.Errorf("the session was not done with its %d refusals written", n)
				}
			})
		})
	}

	t.Run("the input ends inside a write", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			inSend := make(chan struct{})
			ch := &heldChannel{hold: make(chan struct{})}
			ch.enter = sync.OnceFunc(func() { close(inSend) })
			ch.answer = func(call int32) ([]byte, error) {
				if call == 1 {
					return requestBody(1, "textDocument/hover"), nil
				}
				<-inSend
				return nil, io.EOF
			}
			c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
			synctest.Wait()
			if isClosed(c.done) {
				t.Error("the session was done while its one refusal was being written")
			}
			close(ch.hold)
			synctest.Wait()
			if !isClosed(c.done) {
				t.Error("the session was not done once its refusal was written")
			}
		})
	})
}

// The session ends as soon as nothing is owed, never at drainWait: an
// answered request, a failed refusal write, an answer that comes late, or a
// notification jrpc2 takes after the input's end.
func TestStoppableChannel_TheDrainEndsWhenNothingIsOwed(t *testing.T) {
	t.Parallel()
	answer := []byte(`{"jsonrpc":"2.0","id":1,"result":null}`)
	for _, tt := range []struct {
		name   string
		fail   bool
		script func(call int32) ([]byte, error)
		act    func(c *stoppableChannel)
		want   time.Duration
	}{
		{"an answered request", false, initializeThenEOF, func(c *stoppableChannel) {
			_, _ = c.Recv()
			_ = c.Send(answer)
		}, 0},
		{"an answer a second after the input's end", false, initializeThenEOF, func(c *stoppableChannel) {
			_, _ = c.Recv()
			go func() {
				time.Sleep(time.Second)
				_ = c.Send(answer)
			}()
		}, time.Second},
		{"a notification taken after the input's end", false, func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(1, "initialize"), nil
			case 2:
				return []byte(`{"jsonrpc":"2.0","method":"initialized","params":{}}`), nil
			}
			return nil, io.EOF
		}, func(c *stoppableChannel) {
			synctest.Wait()
			_, _ = c.Recv()
			_ = c.Send(answer)
		}, 0},
		{"a failed refusal write", true, func(call int32) ([]byte, error) {
			if call <= 2 {
				return requestBody(call, "textDocument/hover"), nil
			}
			return nil, io.EOF
		}, func(*stoppableChannel) {}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ch := &heldChannel{answer: tt.script, fail: tt.fail}
				c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
				start := time.Now()
				tt.act(c)
				for {
					if _, err := c.Recv(); err != nil {
						break
					}
				}
				if got := time.Since(start); got != tt.want {
					t.Errorf("the session ended after %v, want %v", got, tt.want)
				}
			})
		})
	}
}

// Once a refusal's write failed, a refusal queued after it is dropped, so the
// session ends when the input does and not at drainWait.
func TestStoppableChannel_ARefusalAfterAFailedWriteHoldsNoDrain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		ch := &heldChannel{fail: true}
		ch.answer = func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(1, "textDocument/hover"), nil
			case 2:
				<-release
				return requestBody(2, "textDocument/hover"), nil
			}
			return nil, io.EOF
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		synctest.Wait()
		start := time.Now()
		close(release)
		for {
			if _, err := c.Recv(); err != nil {
				break
			}
		}
		if got := time.Since(start); got != 0 {
			t.Errorf("the session ended after %v, want 0s", got)
		}
	})
}

func initializeThenEOF(call int32) ([]byte, error) {
	if call == 1 {
		return requestBody(1, "initialize"), nil
	}
	return nil, io.EOF
}

// The gate forwards to jrpc2, and answers itself, by the session's rules: a
// notification is dropped before initialize and after shutdown, a message with
// a null ID is a notification, a message in another charset draws an error only
// when it has an ID jrpc2 reads, and a batch draws one error and moves no state.
func TestStoppableChannel_WhatTheGateForwardsAndAnswers(t *testing.T) {
	t.Parallel()
	type input struct {
		bits    string
		charset bool
	}
	for _, tt := range []struct {
		name      string
		inputs    []input
		forwarded []string // the methods jrpc2 receives
		replies   []string // the gate's own answers, as "id code"
	}{
		{"a null ID before initialize", []input{{bits: `{"jsonrpc":"2.0","id":null,"method":"textDocument/hover"}`}}, nil, nil},
		{"a notification before initialize", []input{{bits: `{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{}}`}}, nil, nil},
		{"a notification after shutdown", []input{
			{bits: string(requestBody(1, "initialize"))},
			{bits: string(requestBody(2, "shutdown"))},
			{bits: `{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{}}`},
		}, []string{"initialize", "shutdown"}, nil},
		{"a notification in another charset", []input{{bits: `{"jsonrpc":"2.0","id":null,"method":"x"}`, charset: true}}, nil, nil},
		{"a request in another charset", []input{{bits: string(requestBody(3, "initialize")), charset: true}}, nil, []string{"3 -32600"}},
		{"a response in another charset", []input{{bits: `{"jsonrpc":"2.0","id":3,"result":null}`, charset: true}}, nil, []string{"3 -32600"}},
		{"an empty method in another charset", []input{{bits: `{"jsonrpc":"2.0","id":5,"method":""}`, charset: true}}, nil, []string{"5 -32600"}},
		{"a request jrpc2 refuses in another charset", []input{{bits: `{"jsonrpc":"1.0","id":4,"method":"initialize"}`, charset: true}}, nil, []string{"4 -32600"}},
		{"an empty batch in another charset", []input{{bits: `[]`, charset: true}}, nil, []string{"null -32600"}},
		{"a batch in another charset", []input{{bits: `[` + string(requestBody(3, "initialize")) + `]`, charset: true}}, nil, []string{"null -32600"}},
		{"a bracket that opens no JSON in another charset", []input{{bits: `[{"jsonrpc":"2.0","id":3`, charset: true}}, nil, nil},
		{"members named in another case in another charset", []input{{bits: `{"jsonrpc":"2.0","ID":3,"Method":"initialize"}`, charset: true}}, nil, nil},
		{"a request holding a null error member", []input{
			{bits: `{"jsonrpc":"2.0","id":1,"method":"textDocument/hover","error":null}`},
			{bits: `{"jsonrpc":"2.0","id":2,"method":"initialize","error":null}`},
			{bits: `{"jsonrpc":"2.0","id":3,"method":"initialize","error":null}`},
		}, []string{"initialize"}, []string{"1 -32002", "3 -32600"}},
		{"a batch", []input{
			{bits: `[` + string(requestBody(1, "initialize")) + `]`},
			{bits: string(requestBody(2, "initialize"))},
		}, []string{"initialize"}, []string{"null -32600"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ch := &heldChannel{}
				ch.answer = func(call int32) ([]byte, error) {
					if int(call) > len(tt.inputs) {
						return nil, io.EOF
					}
					in := tt.inputs[call-1]
					if in.charset {
						return []byte(in.bits), &charsetError{header: "application/vscode-jsonrpc; charset=latin1"}
					}
					return []byte(in.bits), nil
				}
				c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
				var forwarded []string
				for {
					bits, err := c.Recv()
					if err != nil {
						break
					}
					m, ok := callOf(bits)
					if !ok {
						t.Fatalf("the gate forwarded %s, which jrpc2 runs no handler for", bits)
					}
					forwarded = append(forwarded, m.Method)
					if m.ID != "" {
						_ = c.Send(fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%s,"result":null}`, m.ID))
					}
				}
				synctest.Wait()
				var replies []string
				ch.mu.Lock()
				for _, bits := range ch.sent {
					var r struct {
						ID    json.RawMessage `json:"id"`
						Error *struct {
							Code int `json:"code"`
						} `json:"error"`
					}
					if json.Unmarshal(bits, &r) == nil && r.Error != nil {
						replies = append(replies, fmt.Sprint(string(r.ID), " ", r.Error.Code))
					}
				}
				ch.mu.Unlock()
				if !slices.Equal(forwarded, tt.forwarded) {
					t.Errorf("jrpc2 received %v, want %v", forwarded, tt.forwarded)
				}
				if !slices.Equal(replies, tt.replies) {
					t.Errorf("the gate answered %v, want %v", replies, tt.replies)
				}
			})
		})
	}
}

// Only initialize's own failure returns the gate to uninitialized: an error
// response written under initialize's ID leaves the session initialized.
func TestStoppableChannel_AnErrorUnderInitializesIDLeavesTheSessionInitialized(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		ch := &heldChannel{}
		ch.answer = func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(1, "initialize"), nil
			case 2:
				<-release
				return requestBody(2, "textDocument/hover"), nil
			}
			return nil, io.EOF
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		if err := c.Send([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"duplicate request ID"}}`)); err != nil {
			t.Fatal(err)
		}
		close(release)
		bits, err := c.Recv()
		if err != nil {
			t.Fatalf("the request after the error drew no forward: %v", err)
		}
		if m, ok := callOf(bits); !ok || m.Method != "textDocument/hover" {
			t.Errorf("the gate forwarded %s, want the hover", bits)
		}
		synctest.Wait()
		if got := ch.sends(); got != 1 {
			t.Errorf("the channel carried %d messages, want the one error the test sent", got)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":2,"result":null}`))
	})
}

// A request under an ID not yet answered is refused by the gate and moves no
// state, since jrpc2 would run no handler for it; once the answer is being
// written, the ID may be used again.
func TestStoppableChannel_ARequestUnderAnOpenIDMovesNoState(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		inputs := [][]byte{
			requestBody(1, "initialize"),
			requestBody(2, "textDocument/hover"),
			requestBody(2, "shutdown"),
			requestBody(1, "initialize"),
			requestBody(1, "initialize"),
		}
		step := make(chan struct{})
		block := make(chan struct{})
		defer close(block)
		ch := &heldChannel{}
		ch.answer = func(call int32) ([]byte, error) {
			if int(call) > len(inputs) {
				<-block
				return nil, io.EOF
			}
			<-step
			return inputs[call-1], nil
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		state := func() sessionState {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.state
		}
		refusedIDs := func() []string {
			ch.mu.Lock()
			defer ch.mu.Unlock()
			var ids []string
			for _, bits := range ch.sent {
				var r struct {
					ID    json.RawMessage `json:"id"`
					Error *jrpc2.Error    `json:"error"`
				}
				if json.Unmarshal(bits, &r) == nil && r.Error != nil && r.Error.Code == jrpc2.InvalidRequest {
					ids = append(ids, string(r.ID))
				}
			}
			return ids
		}
		recvMethod := func() string {
			bits, err := c.Recv()
			if err != nil {
				t.Fatalf("Recv: %v", err)
			}
			m, _ := callOf(bits)
			return m.Method
		}

		step <- struct{}{}
		if got := recvMethod(); got != "initialize" {
			t.Fatalf("jrpc2 received %q, want initialize", got)
		}
		step <- struct{}{}
		if got := recvMethod(); got != "textDocument/hover" {
			t.Fatalf("jrpc2 received %q, want the hover", got)
		}
		step <- struct{}{}
		synctest.Wait()
		if got := state(); got != initialized {
			t.Errorf("a shutdown under the hover's open ID moved the state to %d", got)
		}
		c.initializeFailed()
		step <- struct{}{}
		synctest.Wait()
		if got := state(); got != uninitialized {
			t.Errorf("an initialize under its predecessor's open ID moved the state to %d", got)
		}
		if got := refusedIDs(); !slices.Equal(got, []string{"2", "1"}) {
			t.Errorf("the gate refused %v, want [2 1]", got)
		}
		ch.enter = func() {
			ch.enter = nil
			step <- struct{}{}
			synctest.Wait()
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid params"}}`))
		if got := recvMethod(); got != "initialize" {
			t.Errorf("an initialize under an ID whose answer was being written reached jrpc2 as %q", got)
		}
		if got := state(); got != initialized {
			t.Errorf("the state after the reused ID's initialize = %d, want initialized", got)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":2,"result":null}`))
		c.stop()
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after stop = %v, want io.EOF", err)
		}
	})
}

// A message jrpc2 refuses under an open ID is refused by the gate: jrpc2 never
// writes a second answer under that ID, so the ID stays open and the drain still
// waits for the request that holds it. Under a free ID it goes to jrpc2 and holds
// the ID until its answer, and the drain waits for that answer too.
func TestStoppableChannel_ARefusedMessageUnderAnOpenIDNeverFreesIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		inputs := [][]byte{
			requestBody(1, "initialize"),
			requestBody(5, "textDocument/hover"),
			[]byte(`{"jsonrpc":"2.0","id":5,"method":"x","extra":1}`),
			requestBody(5, "shutdown"),
			[]byte(`{"jsonrpc":"1.0","id":6,"method":"x"}`),
			requestBody(6, "textDocument/hover"),
		}
		ch := &heldChannel{}
		ch.answer = func(call int32) ([]byte, error) {
			if int(call) > len(inputs) {
				return nil, io.EOF
			}
			return inputs[call-1], nil
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		var forwarded []string
		for range 3 {
			bits, err := c.Recv()
			if err != nil {
				t.Fatalf("Recv: %v", err)
			}
			forwarded = append(forwarded, string(bits))
		}
		if want := []string{string(inputs[0]), string(inputs[1]), string(inputs[4])}; !slices.Equal(forwarded, want) {
			t.Errorf("jrpc2 received %q, want %q", forwarded, want)
		}
		synctest.Wait()
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		synctest.Wait()
		c.mu.Lock()
		state, done := c.state, c.isDone
		c.mu.Unlock()
		if state != initialized {
			t.Errorf("a shutdown under the hover's open ID moved the state to %d", state)
		}
		if done {
			t.Error("the session ended while the hover was not answered")
		}
		var refused []string
		ch.mu.Lock()
		for _, bits := range ch.sent {
			var r struct {
				ID    json.RawMessage `json:"id"`
				Error *jrpc2.Error    `json:"error"`
			}
			if json.Unmarshal(bits, &r) == nil && r.Error != nil && r.Error.Message == idInUse {
				refused = append(refused, string(r.ID))
			}
		}
		ch.mu.Unlock()
		if !slices.Equal(refused, []string{"5", "5", "6"}) {
			t.Errorf("the gate refused %v as in use, want [5 5 6]", refused)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":5,"result":null}`))
		synctest.Wait()
		c.mu.Lock()
		done = c.isDone
		c.mu.Unlock()
		if done {
			t.Error("the session ended while the refused message under 6 was not answered")
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":6,"error":{"code":-32600,"message":"invalid version marker"}}`))
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after every answer = %v, want io.EOF", err)
		}
	})
}

// initializeFailed returns the gate to uninitialized, and leaves a shutdown that
// arrived meanwhile as it stands.
func TestStoppableChannel_InitializeFailedKeepsAShutdown(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		methods []string
		want    sessionState
	}{
		{"after initialize", []string{"initialize"}, uninitialized},
		{"after shutdown", []string{"initialize", "shutdown"}, shutDown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				block := make(chan struct{})
				defer close(block)
				ch := &heldChannel{}
				ch.answer = func(call int32) ([]byte, error) {
					if int(call) <= len(tt.methods) {
						return requestBody(call, tt.methods[call-1]), nil
					}
					<-block
					return nil, io.EOF
				}
				c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
				defer c.stop()
				synctest.Wait()
				c.initializeFailed()
				c.mu.Lock()
				got := c.state
				c.mu.Unlock()
				if got != tt.want {
					t.Errorf("the state after initializeFailed = %d, want %d", got, tt.want)
				}
			})
		})
	}
}
