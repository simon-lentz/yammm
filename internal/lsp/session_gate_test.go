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
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/creachadair/jrpc2"
)

// heldChannel answers each Recv from answer, with the number of the call, and records each Send. With hold
// set, each Send waits for one value from hold.
type heldChannel struct {
	recvs  atomic.Int32
	answer func(call int32) ([]byte, error)
	hold   chan struct{}
	fail   bool
	enter  func() // when set, called as each Send starts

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

// Each write the writer finishes lets one more read go on.
func TestStoppableChannel_TheReadWaitsPastMaxReplies(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// The input ends after the counted reads, so a read with no bound fails on the count and the session
		// still ends.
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

// The session still owes an answer when stop runs.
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

// A write the writer is inside holds the session too.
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

// The cases are an answered request, a failed refusal write, a late answer and a notification jrpc2 takes
// after the input's end.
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
		{"an answer a second after the input's end", false, func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(1, "initialize"), nil
			case 2:
				return requestBody(2, "textDocument/hover"), nil
			}
			return nil, io.EOF
		}, func(c *stoppableChannel) {
			_, _ = c.Recv()
			_ = c.Send(answer)
			_, _ = c.Recv()
			go func() {
				time.Sleep(time.Second)
				_ = c.Send([]byte(`{"jsonrpc":"2.0","id":2,"result":null}`))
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
			_, _ = c.Recv()
			_ = c.Send(answer)
			synctest.Wait()
			_, _ = c.Recv()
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

// A failed write is the client's disconnect whoever wrote: the gate, jrpc2's answer or its push.
func TestStoppableChannel_AFailedWriteEndsTheSession(t *testing.T) {
	t.Parallel()
	for name, write := range map[string]func(*stoppableChannel){
		"refusal":      func(c *stoppableChannel) { c.reply("1", jrpc2.InvalidRequest, "refused") },
		"answer":       func(c *stoppableChannel) { _ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":null}`)) },
		"notification": func(c *stoppableChannel) { _ = c.Send([]byte(`{"jsonrpc":"2.0","method":"x"}`)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				open := make(chan struct{})
				defer close(open)
				c := newStoppableChannel(&heldChannel{
					answer: func(int32) ([]byte, error) { <-open; return nil, io.EOF },
					fail:   true,
				}, slog.New(slog.DiscardHandler))
				write(c)
				if _, err := c.Recv(); !errors.Is(err, io.EOF) {
					t.Errorf("Recv = %v after a failed write, want io.EOF", err)
				}
				if err := c.inputErr(); err != nil {
					t.Errorf("the session ended with %v, want a clean end", err)
				}
			})
		})
	}
}

func initializeThenEOF(call int32) ([]byte, error) {
	if call == 1 {
		return requestBody(1, "initialize"), nil
	}
	return nil, io.EOF
}

// The rules are those of the package doc's Lifecycle section.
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

// Only the first answer under initialize's ID ends initializing.
func TestStoppableChannel_ALaterErrorUnderInitializesIDLeavesTheSessionInitialized(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ch := &heldChannel{}
		ch.answer = func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(1, "initialize"), nil
			case 2:
				return requestBody(1, "textDocument/hover"), nil
			}
			return nil, io.EOF
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		if err := c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`)); err != nil {
			t.Fatal(err)
		}
		bits, err := c.Recv()
		if err != nil {
			t.Fatalf("the request after initialize's answer drew no forward: %v", err)
		}
		if m, ok := callOf(bits); !ok || m.Method != "textDocument/hover" {
			t.Errorf("the gate forwarded %s, want the hover", bits)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"internal error"}}`))
		c.mu.Lock()
		got := c.state
		c.mu.Unlock()
		if got != initialized {
			t.Errorf("an error under initialize's ID after its answer moved the state to %d", got)
		}
	})
}

// The writer is held in the write of a first refusal under ID 5, so the refusal under ID 1 waits behind it,
// unwritten.
func TestStoppableChannel_ARefusalHoldsItsIDUntilItIsWritten(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		ch := &heldChannel{hold: make(chan struct{})}
		ch.answer = func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(5, "textDocument/hover"), nil
			case 2:
				return requestBody(1, "textDocument/hover"), nil
			case 3:
				return requestBody(1, "initialize"), nil
			}
			<-block
			return nil, io.EOF
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		synctest.Wait()
		c.mu.Lock()
		state, queued := c.state, len(c.queue)
		c.mu.Unlock()
		if state != uninitialized || queued != 0 {
			t.Errorf("initialize under a held ID left state %d and %d messages for jrpc2, want %d and 0", state, queued, uninitialized)
		}
		close(ch.hold)
		synctest.Wait()
		var codes []int
		ch.mu.Lock()
		for _, bits := range ch.sent {
			var r struct {
				ID    int `json:"id"`
				Error struct {
					Code int `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(bits, &r); err != nil {
				t.Errorf("the gate wrote %s, want an answer", bits)
			}
			if r.ID == 1 {
				codes = append(codes, r.Error.Code)
			}
		}
		ch.mu.Unlock()
		if want := []int{int(serverNotInitialized), int(jrpc2.InvalidRequest)}; !slices.Equal(codes, want) {
			t.Errorf("the answers under ID 1 carry codes %v, want %v", codes, want)
		}
		c.stop()
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after stop = %v, want io.EOF", err)
		}
	})
}

// The ID stays in use until jrpc2 answers the message that holds it.
func TestStoppableChannel_ARefusalUnderAHeldIDFreesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		var entered atomic.Int32
		refused := make(chan struct{})
		ch := &heldChannel{enter: func() {
			if entered.Add(1) == 2 {
				close(refused)
			}
		}}
		ch.answer = func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(9, "initialize"), nil
			case 2, 3:
				return requestBody(1, "textDocument/hover"), nil
			case 4:
				<-refused // the refusal of the second hover under ID 1 is written
				return requestBody(1, "shutdown"), nil
			}
			<-block
			return nil, io.EOF
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		if err := c.Send([]byte(`{"jsonrpc":"2.0","id":9,"result":{}}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		c.mu.Lock()
		state, queued := c.state, len(c.queue)
		c.mu.Unlock()
		if state != initialized || queued != 0 {
			t.Errorf("shutdown under an ID jrpc2 still holds left state %d and %d messages for jrpc2, want %d and 0", state, queued, initialized)
		}
		if n := ch.sends(); n != 3 {
			t.Errorf("the gate wrote %d answers, want initialize's and two refusals", n)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":null}`))
		c.stop()
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after stop = %v, want io.EOF", err)
		}
	})
}

// The ID is free once the gate's refusal is being written, and an answer jrpc2 writes under it waits for that
// write.
func TestStoppableChannel_AnswersUnderOneIDAreWrittenInOrder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		var entered atomic.Int32
		began := make(chan struct{})
		ch := &heldChannel{hold: make(chan struct{}), enter: func() {
			if entered.Add(1) == 1 {
				close(began)
			}
		}}
		ch.answer = func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(1, "textDocument/hover"), nil
			case 2:
				<-began // the refusal under ID 1 is being written
				return requestBody(1, "initialize"), nil
			}
			<-block
			return nil, io.EOF
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		synctest.Wait()
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		written := make(chan struct{})
		go func() {
			_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
			close(written)
		}()
		synctest.Wait()
		if n := entered.Load(); n != 1 {
			t.Errorf("%d writes began while the refusal under ID 1 was being written, want 1", n)
		}
		close(ch.hold)
		<-written
		ch.mu.Lock()
		if len(ch.sent) != 2 || !bytes.Contains(ch.sent[0], []byte(`"error"`)) {
			t.Errorf("the gate wrote %q, want the refusal under ID 1 before initialize's answer", ch.sent)
		}
		ch.mu.Unlock()
		c.stop()
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after stop = %v, want io.EOF", err)
		}
	})
}

func TestStoppableChannel_NothingIsReadWhileInitializesAnswerIsWritten(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		ch := &heldChannel{hold: make(chan struct{})}
		ch.answer = func(call int32) ([]byte, error) {
			switch call {
			case 1:
				return requestBody(1, "initialize"), nil
			case 2:
				return requestBody(2, "textDocument/hover"), nil
			}
			<-block
			return nil, io.EOF
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		written := make(chan struct{})
		go func() {
			_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
			close(written)
		}()
		synctest.Wait()
		if n := ch.recvs.Load(); n != 1 {
			t.Errorf("the gate read %d messages while initialize's answer was being written, want 1", n)
		}
		close(ch.hold)
		<-written
		synctest.Wait()
		if n := ch.recvs.Load(); n < 2 {
			t.Errorf("the gate read %d messages after initialize's answer was written, want the hover read", n)
		}
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":2,"result":null}`))
		c.stop()
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after stop = %v, want io.EOF", err)
		}
	})
}

// An initialize after shutdown is refused because the server has shut down, not because initialize came
// twice.
func TestStoppableChannel_ARefusalNamesItsReason(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		inputs := [][]byte{
			requestBody(1, "initialize"),
			requestBody(2, "shutdown"),
			requestBody(3, "initialize"),
			requestBody(4, "initialize"),
		}
		block := make(chan struct{})
		defer close(block)
		ch := &heldChannel{}
		ch.answer = func(call int32) ([]byte, error) {
			if int(call) > len(inputs) {
				<-block
				return nil, io.EOF
			}
			return inputs[call-1], nil
		}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		if _, err := c.Recv(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		got := map[string]string{}
		ch.mu.Lock()
		for _, bits := range ch.sent {
			var r struct {
				ID    json.RawMessage `json:"id"`
				Error *jrpc2.Error    `json:"error"`
			}
			if json.Unmarshal(bits, &r) == nil && r.Error != nil {
				got[string(r.ID)] = r.Error.Message
			}
		}
		ch.mu.Unlock()
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":2,"result":null}`))
		c.stop()
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after stop = %v, want io.EOF", err)
		}
		for _, id := range []string{"3", "4"} {
			if got[id] != "the server has shut down" {
				t.Errorf("the initialize under %s after shutdown drew %q, want %q", id, got[id], "the server has shut down")
			}
		}
	})
}

// The gate reads nothing while initialize is unanswered, so the next message finds its ID free.
func TestStoppableChannel_ARequestUnderAnOpenIDMovesNoState(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		inputs := [][]byte{
			requestBody(1, "initialize"),
			requestBody(1, "initialize"),
			requestBody(2, "textDocument/hover"),
			requestBody(2, "shutdown"),
		}
		block := make(chan struct{})
		defer close(block)
		ch := &heldChannel{}
		ch.answer = func(call int32) ([]byte, error) {
			if int(call) > len(inputs) {
				<-block
				return nil, io.EOF
			}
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
				if json.Unmarshal(bits, &r) == nil && r.Error != nil && r.Error.Message == idInUse {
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

		if got := recvMethod(); got != "initialize" {
			t.Fatalf("jrpc2 received %q, want initialize", got)
		}
		synctest.Wait()
		if got, n := state(), ch.recvs.Load(); got != initializing || n != 1 {
			t.Errorf("while initialize was unanswered the state was %d after %d reads, want initializing after one", got, n)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid params"}}`))
		if got := recvMethod(); got != "initialize" {
			t.Errorf("an initialize retried under the failed one's ID reached jrpc2 as %q", got)
		}
		if got := state(); got != initializing {
			t.Errorf("the state after the retried initialize = %d, want initializing", got)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		if got := recvMethod(); got != "textDocument/hover" {
			t.Fatalf("jrpc2 received %q, want the hover", got)
		}
		synctest.Wait()
		if got := state(); got != initialized {
			t.Errorf("a shutdown under the hover's open ID moved the state to %d", got)
		}
		if got := refusedIDs(); !slices.Equal(got, []string{"2"}) {
			t.Errorf("the gate refused %v as in use, want [2]", got)
		}
		_ = c.Send([]byte(`{"jsonrpc":"2.0","id":2,"result":null}`))
		c.stop()
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Errorf("Recv after stop = %v, want io.EOF", err)
		}
	})
}

// jrpc2 never writes a second answer under an open ID, so the gate refuses the message and the drain still
// waits. Under a free ID the message goes to jrpc2 and holds the ID until its answer.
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
		for k := range 3 {
			if k == 1 {
				_ = c.Send([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
			}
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

// The message after initialize is judged against its outcome, and a later answer under its ID moves nothing.
func TestStoppableChannel_InitializesAnswerEndsInitializing(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name      string
		methods   []string
		succeeded bool
		want      sessionState
		refused   []string // the codes the gate answers with
	}{
		{"a failed initialize", []string{"initialize"}, false, uninitialized, nil},
		{"a successful initialize", []string{"initialize"}, true, initialized, nil},
		{"a shutdown after a failed initialize", []string{"initialize", "shutdown"}, false, uninitialized, []string{"-32002"}},
		{"a shutdown after a successful initialize", []string{"initialize", "shutdown"}, true, shutDown, nil},
		{"no initialize", nil, true, uninitialized, nil},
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
				if n := ch.recvs.Load(); len(tt.methods) > 0 && n != 1 {
					t.Errorf("the gate read %d messages while initialize ran, want 1", n)
				}
				answer := `{"jsonrpc":"2.0","id":1,"result":{}}`
				if !tt.succeeded {
					answer = `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid params"}}`
				}
				_ = c.Send([]byte(answer))
				synctest.Wait()
				c.mu.Lock()
				got := c.state
				c.mu.Unlock()
				if got != tt.want {
					t.Errorf("the state after an answer that succeeded=%t = %d, want %d", tt.succeeded, got, tt.want)
				}
				var refused []string
				ch.mu.Lock()
				for _, bits := range ch.sent {
					var r struct {
						ID    json.RawMessage `json:"id"`
						Error *jrpc2.Error    `json:"error"`
					}
					if json.Unmarshal(bits, &r) == nil && r.Error != nil && string(r.ID) != "1" {
						refused = append(refused, strconv.Itoa(int(r.Error.Code)))
					}
				}
				ch.mu.Unlock()
				if !slices.Equal(refused, tt.refused) {
					t.Errorf("the gate answered %v, want %v", refused, tt.refused)
				}
			})
		})
	}
}

// A $/cancelRequest cancels an open request's handler while it runs, refuses its start when it has not, and
// names a request by its ID however the client spaced it.
func TestStoppableChannel_CancelRequestCancelsAnOpenRequest(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		ch := &heldChannel{answer: func(int32) ([]byte, error) {
			<-block
			return nil, io.EOF
		}}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		c.mu.Lock()
		c.state = initialized
		c.mu.Unlock()
		for _, msg := range []string{
			`{"jsonrpc":"2.0","id":"a-7","method":"textDocument/hover"}`,
			`{"jsonrpc":"2.0","id":12,"method":"textDocument/hover"}`,
		} {
			c.admit([]byte(msg))
		}

		ctx, cancel := context.WithCancel(t.Context())
		if !c.startHandler(`"a-7"`, cancel) {
			t.Fatal("a request no cancel named was refused its start")
		}
		c.admit([]byte(`{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id": "a-7"}}`))
		c.admit([]byte(`{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":12}}`))
		c.admit([]byte(`{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":13}}`))
		if ctx.Err() == nil {
			t.Error("the running handler's context was not cancelled")
		}
		if !c.endHandler(`"a-7"`) {
			t.Error("the running request does not read as cancelled")
		}
		if c.startHandler("12", func() {}) {
			t.Error("the queued request was started after its cancel")
		}
		c.mu.Lock()
		_, unopened := c.cancelled["13"]
		c.mu.Unlock()
		if unopened {
			t.Error("a cancel of no open request was recorded")
		}
		if err := c.Send([]byte(`{"jsonrpc":"2.0","id":12,"error":{"code":-32800,"message":"request cancelled"}}`)); err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		_, kept := c.cancelled["12"]
		c.mu.Unlock()
		if kept {
			t.Error("the cancel outlived its request's answer")
		}
		c.stop()
	})
}

// jrpc2 answers a cancelled request with its own code, and the protocol's is RequestCancelled.
func TestStoppableChannel_ACancelledRequestIsAnsweredRequestCancelled(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		ch := &heldChannel{answer: func(int32) ([]byte, error) {
			<-block
			return nil, io.EOF
		}}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		for _, msg := range []string{
			`{"jsonrpc":"2.0","id":3,"error":{"code":-32097,"message":"request cancelled"}}`,
			`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"internal error"}}`,
		} {
			if err := c.Send([]byte(msg)); err != nil {
				t.Fatal(err)
			}
		}
		var codes []jrpc2.Code
		for _, b := range ch.sent {
			var resp struct {
				Error struct{ Code jrpc2.Code } `json:"error"`
			}
			if err := json.Unmarshal(b, &resp); err != nil {
				t.Fatal(err)
			}
			codes = append(codes, resp.Error.Code)
		}
		if !slices.Equal(codes, []jrpc2.Code{requestCancelledCode, jrpc2.InternalError}) {
			t.Errorf("sent codes %v, want RequestCancelled then InternalError", codes)
		}
		c.stop()
	})
}

// A cancel of an ID the gate itself answers is forgotten with the answer, so the ID used again runs.
func TestStoppableChannel_ACancelOfARefusalEndsWithItsAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		ch := &heldChannel{answer: func(int32) ([]byte, error) {
			<-block
			return nil, io.EOF
		}}
		c := newStoppableChannel(ch, slog.New(slog.DiscardHandler))
		c.mu.Lock()
		c.state = initialized
		c.mu.Unlock()
		c.writer <- struct{}{}
		c.admit(requestBody(7, "initialize"))
		c.admit([]byte(`{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":7}}`))
		<-c.writer
		synctest.Wait()

		if ch.sends() != 1 {
			t.Fatalf("the refusal was not written: %d sends", ch.sends())
		}
		if !c.startHandler("7", func() {}) {
			t.Error("ID 7 used again was refused its start by the answered request's cancel")
		}
		c.stop()
	})
}
