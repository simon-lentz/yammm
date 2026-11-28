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

func initializeThenEOF(call int32) ([]byte, error) {
	if call == 1 {
		return requestBody(1, "initialize"), nil
	}
	return nil, io.EOF
}

// The gate forwards to jrpc2, and answers itself, by the session's rules: a
// notification is dropped before initialize and after shutdown, a message with
// a null ID is a notification, a message in another charset draws an error only
// when it is a request, and a batch draws one error and moves no state.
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
					m, ok := parseCall(bits)
					if !ok {
						t.Fatalf("the gate forwarded %s, which jrpc2 runs no handler for", bits)
					}
					forwarded = append(forwarded, m.method)
					if m.id != nil {
						_ = c.Send(fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%s,"result":null}`, m.id))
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
