package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// read is what one read of the client's channel returns.
type read struct {
	body string
	err  error
}

// client is the channel under a gate, played by the test.
type client struct {
	input chan read     // what the client sent and the gate has not read. Its close is the input's end.
	block chan struct{} // when not nil, each write waits for a value or the close
	fail  bool          // each write fails

	buffer []byte // the body last read, which the next read overwrites
	ended  sync.Once
	mu     sync.Mutex
	began  int
	wrote  []string
}

func (c *client) Recv() ([]byte, error) {
	r, ok := <-c.input
	if !ok {
		return nil, io.EOF
	}
	c.buffer = append(c.buffer[:0], r.body...)
	return c.buffer, r.err
}

func (c *client) Send(body []byte) error {
	c.mu.Lock()
	c.began++
	c.mu.Unlock()
	if c.block != nil {
		<-c.block
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wrote = append(c.wrote, string(body))
	if c.fail {
		return errors.New("write failed")
	}
	return nil
}

func (*client) Close() error { return nil }

// send gives the gate messages to read.
func (c *client) send(bodies ...string) {
	for _, body := range bodies {
		c.input <- read{body: body}
	}
}

func (c *client) endInput() { c.ended.Do(func() { close(c.input) }) }

// gate is a session gate between a client and jrpc2, both played by the test.
type gate struct {
	*stoppableChannel
	*client
}

// newGate starts a gate whose client holds c's settings and sent bodies. It belongs to one [synctest] bubble.
func newGate(t *testing.T, c *client, bodies ...string) *gate {
	t.Helper()
	c.input = make(chan read, 4096)
	c.send(bodies...)
	g := &gate{stoppableChannel: newStoppableChannel(c, slog.New(slog.DiscardHandler)), client: c}
	t.Cleanup(func() {
		g.stop()
		c.endInput()
		if c.block != nil {
			close(c.block)
		}
		time.Sleep(drainWait)
	})
	return g
}

// Recv and Send are jrpc2's ends.
func (g *gate) Recv() ([]byte, error)  { return g.stoppableChannel.Recv() }
func (g *gate) Send(body []byte) error { return g.stoppableChannel.Send(body) }

// take returns every message the gate holds for jrpc2, taken one by one.
func (g *gate) take(t *testing.T) []string {
	t.Helper()
	var taken []string
	for {
		synctest.Wait()
		g.stoppableChannel.mu.Lock()
		held := len(g.queue)
		g.stoppableChannel.mu.Unlock()
		if held == 0 {
			return taken
		}
		body, err := g.Recv()
		require.NoError(t, err)
		taken = append(taken, string(body))
	}
}

// answer is jrpc2's answer to the message under id.
func (g *gate) answer(id int) {
	_ = g.Send(fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%d,"result":null}`, id))
}

// refusals returns the errors written to the client since the last call, each as its ID, code and message.
func (g *gate) refusals(t *testing.T) []string {
	t.Helper()
	synctest.Wait()
	g.client.mu.Lock()
	defer g.client.mu.Unlock()
	var out []string
	for _, body := range g.wrote {
		var m struct {
			ID    json.RawMessage `json:"id"`
			Error *jrpc2.Error    `json:"error"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &m))
		if m.Error != nil {
			out = append(out, fmt.Sprintf("%s %d %s", m.ID, m.Error.Code, m.Error.Message))
		}
	}
	g.wrote = nil
	return out
}

// initialize carries the session through initialize under ID 0.
func (g *gate) initialize(t *testing.T) {
	t.Helper()
	g.send(request(0, "initialize"))
	require.Len(t, g.take(t), 1)
	g.answer(0)
	synctest.Wait()
}

func notification(method string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","method":%q}`, method)
}

func (g *gate) isDone() bool {
	synctest.Wait()
	select {
	case <-g.done:
		return true
	default:
		return false
	}
}

func request(id int, method string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q}`, id, method)
}

// jrpc2 answers each message it takes. With initialize's answer it sends a request of its own, under ID 1.
func TestGate_WhatItForwardsAndAnswers(t *testing.T) {
	t.Parallel()
	const (
		latin  = `content type "application/json; charset=latin1": the server reads UTF-8 alone`
		didX   = `{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{}}`
		result = `{"jsonrpc":"2.0","id":1,"result":null}`
	)
	start, shutdown := request(0, "initialize"), request(5, "shutdown")
	utf8 := func(bodies ...string) (reads []read) {
		for _, body := range bodies {
			reads = append(reads, read{body: body})
		}
		return reads
	}
	inLatin := func(body string) read { return read{body, &charsetError{header: "application/json; charset=latin1"}} }
	for name, tt := range map[string]struct {
		sent      []read
		forwarded []string
		refused   []string
	}{
		"before initialize": {
			utf8(didX, `{"jsonrpc":"2.0","id":null,"method":"m"}`, request(2, "m")),
			nil,
			[]string{"2 -32002 the server is not initialized"},
		},
		"initialized": {utf8(start, didX, request(2, "m"), start), []string{start, didX, request(2, "m")}, []string{"0 -32600 initialize may be sent once"}},
		"a notification named for a request": {
			utf8(start, notification("initialize"), notification("shutdown"), request(2, "m")), []string{start, request(2, "m")}, nil,
		},
		"after shutdown": {
			utf8(start, shutdown, didX, request(2, "m"), start),
			[]string{start, shutdown},
			[]string{"2 -32600 the server has shut down", "0 -32600 the server has shut down"},
		},
		"a batch": {
			utf8("["+start+"]", " [ ]"), nil,
			[]string{
				"null -32600 the Language Server Protocol sends one message a frame, never a batch",
				"null -32600 the Language Server Protocol sends one message a frame, never a batch",
			},
		},
		"a body that opens as a batch":      {utf8("["), []string{"["}, nil},
		"requests in another charset":       {[]read{inLatin(start), inLatin(`{"jsonrpc":"1.0","id":4,"method":"m"}`), inLatin(`{"jsonrpc":"2.0","id":5,"method":""}`)}, nil, []string{"0 -32600 " + latin, "4 -32600 " + latin, "5 -32600 " + latin}},
		"batches in another charset":        {[]read{inLatin("[]"), inLatin("[" + start + "]")}, nil, []string{"null -32600 " + latin, "null -32600 " + latin}},
		"no request in another charset":     {[]read{inLatin(didX), inLatin("["), inLatin(`{"jsonrpc":"2.0","ID":3,"Method":"m"}`)}, nil, nil},
		"an answer to nothing":              {[]read{inLatin(result)}, nil, []string{"1 -32600 " + latin}},
		"an answer to the server's request": {utf8(start, result, request(1, "m")), []string{start, result, request(1, "m")}, nil},
		"a second answer to the server's request": {
			utf8(start, result, result, request(1, "m")),
			[]string{start, result, result},
			[]string{"1 -32600 the request ID is in use by a message not yet answered"},
		},
		"an answer whose error does not decode": {
			utf8(start, `{"jsonrpc":"2.0","id":1,"method":"x","error":5}`, request(1, "m")),
			[]string{start, `{"jsonrpc":"2.0","id":1,"method":"x","error":5}`, request(1, "m")},
			nil,
		},
		// The failure goes to the request of the server's own, and the client is told nothing.
		"an answer in another charset": {
			[]read{{body: start}, inLatin(result), {body: request(1, "m")}},
			[]string{start, `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"content type \"application/json; charset=latin1\": the server reads UTF-8 alone"}}`, request(1, "m")},
			nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				g := newGate(t, &client{})
				for _, r := range tt.sent {
					g.input <- r
				}
				var forwarded []string
				for taken := g.take(t); len(taken) > 0; taken = g.take(t) {
					for _, body := range taken {
						forwarded = append(forwarded, body)
						m, ok := parseOne([]byte(body))
						if !ok || !isCall(m) || m.ID == "" || m.Error != nil {
							continue
						}
						if m.Method == "initialize" {
							require.NoError(t, g.Send([]byte(request(1, "client/registerCapability"))))
						}
						require.NoError(t, g.Send([]byte(`{"jsonrpc":"2.0","id":`+m.ID+`,"result":null}`)))
					}
				}
				assert.Equal(t, tt.forwarded, forwarded)
				assert.Equal(t, tt.refused, g.refusals(t))
			})
		})
	}
}

// Each message goes to a jrpc2 server that has a request of its own open under ID 1.
func TestParse_ReadsAMessageAsJrpc2Does(t *testing.T) {
	t.Parallel()
	for _, rest := range []string{
		`"id":1,"method":"m"`,
		`"id":1,"method":"m","params":[]`,
		`"id":1,"method":"m","params":null`,
		`"id":1,"method":"m","params":3`,
		`"id":1,"method":"m","x":1`,
		`"id":1,"method":"m","error":null`,
		`"id":1,"method":"m","error":5`,
		`"id":1,"method":"m","error":"e"`,
		`"id":1,"method":"m","error":[]`,
		`"id":1,"method":"m","error":{}`,
		`"id":1,"method":"m","error":{"code":"c"}`,
		`"id":1,"method":"m","error":{"code":1,"message":"e"}`,
		`"id":1,"method":"m","result":null`,
		`"id":1,"method":"m","result":1`,
		`"id":1,"method":""`,
		`"id":1,"method":7`,
		`"id":1,"method":null`,
		`"id":1,"error":{"code":1,"message":"e"}`,
		`"id":1,"result":null`,
		`"id":1`,
		`"id":"a","method":"m"`,
		`"id":-2,"method":"m"`,
		`"id":null,"method":"m"`,
		`"id":true,"method":"m"`,
		`"id":[1],"method":"m"`,
		`"method":"m"`,
		`"ID":1,"Method":"m"`,
	} {
		for _, body := range []string{`{"jsonrpc":"2.0",` + rest + "}", `{"jsonrpc":"1.0",` + rest + "}", `{"jsonrpc":2,` + rest + "}", "{" + rest + "}", "{" + rest} {
			synctest.Test(t, func(t *testing.T) {
				c := &client{input: make(chan read, 1)}
				ran, answered := false, false
				server := jrpc2.NewServer(everyMethod(handler.Map{"m": func(context.Context, *jrpc2.Request) (any, error) {
					ran = true
					return "done", nil
				}}), &jrpc2.ServerOptions{AllowPush: true}).Start(c)
				go func() {
					_, _ = server.Callback(t.Context(), "call", nil)
					answered = true
				}()
				synctest.Wait()
				c.send(body)
				synctest.Wait()
				m, ok := parseOne([]byte(body))
				assert.Equal(t, answered, ok && m.ID == "1" && isResponse([]byte(body)), "the server's request is answered by %s", body)
				assert.Equal(t, ran, ok && isCall(m), "a handler runs for %s", body)
				c.endInput()
				_ = server.Wait()
			})
		}
	}
}

func TestGate_AnIDIsInUseUntilItsAnswerIsWritten(t *testing.T) {
	t.Parallel()
	const inUse = "-32600 the request ID is in use by a message not yet answered"
	t.Run("a request jrpc2 holds", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			g := newGate(t, &client{})
			g.initialize(t)
			refusedByJrpc2 := `{"jsonrpc":"1.0","id":6,"method":"m"}`
			g.send(request(5, "m"), refusedByJrpc2)
			assert.Equal(t, []string{request(5, "m"), refusedByJrpc2}, g.take(t))
			// A refusal under a held ID does not free it, and the message moves no state.
			for _, body := range []string{`{"jsonrpc":"2.0","id":5,"method":"m","x":1}`, request(5, "shutdown")} {
				g.send(body)
				assert.Equal(t, []string{"5 " + inUse}, g.refusals(t))
			}
			g.send(request(6, "m"))
			assert.Equal(t, []string{"6 " + inUse}, g.refusals(t))
			assert.Empty(t, g.take(t))

			g.client.endInput()
			assert.False(t, g.isDone())
			g.answer(5)
			assert.False(t, g.isDone())
			g.answer(6)
			assert.True(t, g.isDone())
		})
	})
	t.Run("a refusal of the gate's own", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			g := newGate(t, &client{block: make(chan struct{})}, request(5, "m"), request(1, "m"), request(1, "initialize"))
			assert.Empty(t, g.take(t), "the refusal under 1 waits behind the one being written")
			for range 3 {
				g.block <- struct{}{}
			}
			assert.Equal(t, []string{"5 -32002 the server is not initialized", "1 -32002 the server is not initialized", "1 " + inUse}, g.refusals(t))
			g.send(request(1, "initialize"))
			assert.Len(t, g.take(t), 1)
		})
	})
	t.Run("answers under one ID are written in order", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			g := newGate(t, &client{block: make(chan struct{})}, request(1, "m"))
			synctest.Wait()
			g.send(request(1, "initialize"))
			assert.Len(t, g.take(t), 1, "the ID is free once its answer is being written")
			go g.answer(1)
			synctest.Wait()
			assert.Equal(t, 1, g.began)
			g.block <- struct{}{}
			synctest.Wait()
			assert.Equal(t, 2, g.began)
			assert.Len(t, g.refusals(t), 1)
			g.block <- struct{}{}
			assert.Empty(t, g.refusals(t))
		})
	})
}

func TestGate_ReadsNothingUntilInitializesAnswerIsWritten(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		g := newGate(t, &client{block: make(chan struct{})}, request(1, "initialize"), request(2, "m"))
		assert.Len(t, g.take(t), 1)
		assert.Len(t, g.input, 1)
		go g.answer(1)
		assert.Empty(t, g.take(t))
		assert.Len(t, g.input, 1, "the answer is being written")
		g.block <- struct{}{}
		assert.Equal(t, []string{request(2, "m")}, g.take(t))

		// A later error under initialize's ID does not undo it.
		close(g.block)
		g.block = nil
		g.send(request(1, "m"))
		assert.Len(t, g.take(t), 1)
		require.NoError(t, g.Send([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"internal error"}}`)))
		g.send(request(3, "m"))
		assert.Len(t, g.take(t), 1)
	})
}

// An answer under no ID the gate knows is no answer to initialize.
func TestGate_AnAnswerWithoutInitializeInitializesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		g := newGate(t, &client{})
		g.answer(1)
		g.send(request(2, "m"))
		assert.Equal(t, []string{"2 -32002 the server is not initialized"}, g.refusals(t))
	})
}

// A client that sends and takes nothing must not make the server hold its input without bound.
func TestGate_TheReadWaitsAtItsBounds(t *testing.T) {
	t.Parallel()
	t.Run("the messages jrpc2 has not taken", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			g := newGate(t, &client{})
			g.initialize(t)
			const size, count = 1 << 20, readAhead >> 20
			note := `{"jsonrpc":"2.0","method":"m","params":"`
			note += strings.Repeat("x", size-len(note)-len(`"}`)) + `"}`
			for range count + 10 {
				g.send(note)
			}
			synctest.Wait()
			assert.Len(t, g.input, 10)
			_, err := g.Recv()
			require.NoError(t, err)
			synctest.Wait()
			assert.Len(t, g.input, 9)
		})
	})
	t.Run("the refusals the client has not taken", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			g := newGate(t, &client{block: make(chan struct{})})
			for id := range maxReplies + 20 {
				g.send(request(id, "m"))
			}
			synctest.Wait()
			assert.Len(t, g.input, 19, "one refusal is being written")
			for range 10 {
				g.block <- struct{}{}
			}
			synctest.Wait()
			assert.Len(t, g.input, 9)
		})
	})
}

// recvEnd returns what jrpc2's read ends with, how long it took, and how many messages came before.
func (g *gate) recvEnd() (taken int, after time.Duration, err error) {
	began := time.Now()
	for ; ; taken++ {
		if _, err := g.Recv(); err != nil {
			return taken, time.Since(began), err
		}
	}
}

// The session ends when its input ended and every answer it owes is written, or five seconds after its input.
func TestGate_TheSessionsEnd(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		fail   bool
		script func(g *gate) // runs before jrpc2 reads on
		want   error
		after  time.Duration
		taken  int
	}{
		"the input's end":            {script: func(g *gate) { g.client.endInput() }, want: io.EOF},
		"a stop":                     {script: func(g *gate) { g.stop(); g.stop() }, want: io.EOF},
		"a fault of the input":       {script: func(g *gate) { g.input <- read{err: errFraming} }, want: errFraming},
		"a fault after the end":      {script: func(g *gate) { g.client.endInput(); synctest.Wait(); g.stoppableChannel.fail(errFraming) }, want: io.EOF},
		"a fault of a handler":       {script: func(g *gate) { g.stoppableChannel.fail(errHandlerPanicked) }, want: errHandlerPanicked},
		"an answer a second late":    {script: func(g *gate) { g.hold(); g.client.endInput(); go func() { time.Sleep(time.Second); g.answer(1) }() }, want: io.EOF, after: time.Second},
		"an answer that never comes": {script: func(g *gate) { g.hold(); g.client.endInput() }, want: io.EOF, after: drainWait},
		"a stop with an answer owed": {script: func(g *gate) { g.hold(); g.stop(); go func() { time.Sleep(time.Second); g.answer(1) }() }, want: io.EOF, after: time.Second},
		"a fault of a handler, with a message not yet taken": {script: func(g *gate) {
			g.send(request(1, "initialize"))
			synctest.Wait()
			g.stoppableChannel.fail(errHandlerPanicked)
		}, want: errHandlerPanicked},
		"a notification not yet taken": {script: func(g *gate) {
			g.hold()
			g.answer(1)
			g.send(notification("m"))
			synctest.Wait()
			g.client.endInput()
			synctest.Wait()
		}, want: io.EOF, taken: 1},
		"a message not yet taken": {script: func(g *gate) {
			g.send(request(1, "initialize"))
			synctest.Wait()
			g.stop()
		}, want: io.EOF},
		"a refusal the client does not take": {
			fail:   true,
			script: func(g *gate) { g.send(request(1, "m"), request(2, "m")) }, want: io.EOF,
		},
		"an answer the client does not take":      {fail: true, script: func(g *gate) { g.answer(1) }, want: io.EOF},
		"a notification the client does not take": {fail: true, script: func(g *gate) { _ = g.Send([]byte(notification("m"))) }, want: io.EOF},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				g := newGate(t, &client{fail: tt.fail})
				tt.script(g)
				taken, after, err := g.recvEnd()
				require.ErrorIs(t, err, tt.want)
				assert.Equal(t, tt.after, after)
				assert.Equal(t, tt.taken, taken)
			})
		})
	}
}

// hold has jrpc2 take a request under ID 1 and leave it unanswered.
func (g *gate) hold() {
	g.send(request(0, "initialize"), request(1, "m"))
	_, _ = g.Recv()
	g.answer(0)
	_, _ = g.Recv()
}

// The read under way when the session fails delivers one more message, which goes nowhere.
func TestGate_AMessageReadAfterTheFailureIsDropped(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		fail func(*gate)
		body string
	}{
		"a handler's fault":          {func(g *gate) { g.stoppableChannel.fail(errHandlerPanicked) }, "no message"},
		"a write the client refused": {func(g *gate) { g.client.fail = true; g.answer(1) }, request(1, "m")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				g := newGate(t, &client{})
				synctest.Wait()
				tt.fail(g)
				g.refusals(t)
				g.send(tt.body, tt.body)
				assert.Empty(t, g.take(t))
				assert.Len(t, g.input, 1)
				_, after, _ := g.recvEnd()
				assert.Zero(t, after)
			})
		})
	}
}

// The read under way when the gate stops delivers one more message, which is dropped and not answered.
func TestGate_AMessageReadAfterTheStopIsDropped(t *testing.T) {
	t.Parallel()
	for _, body := range []string{request(1, "m"), notification("m")} {
		synctest.Test(t, func(t *testing.T) {
			g := newGate(t, &client{})
			g.hold()
			synctest.Wait()
			g.stop()
			g.send(body, body)
			assert.Empty(t, g.refusals(t))
			assert.Len(t, g.input, 1)
			_, _, err := g.recvEnd()
			assert.ErrorIs(t, err, io.EOF)
		})
	}
}

func TestGate_TheSessionWaitsForItsRefusals(t *testing.T) {
	t.Parallel()
	for refusals := range 3 {
		synctest.Test(t, func(t *testing.T) {
			g := newGate(t, &client{block: make(chan struct{})})
			for id := range refusals {
				g.send(request(id, "m"))
			}
			synctest.Wait()
			g.client.endInput()
			for range refusals {
				assert.False(t, g.isDone())
				g.block <- struct{}{}
			}
			assert.True(t, g.isDone())
		})
	}
}

// The client took an answer late and took no more, so a refusal that comes after is owed to nobody.
func TestGate_ARefusalAfterAFailedWriteIsNotOwed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		g := newGate(t, &client{})
		g.hold()
		g.block = make(chan struct{})
		g.send(request(1, "m"))
		synctest.Wait()
		g.client.fail = true
		close(g.block)
		g.block = nil
		synctest.Wait()
		g.send(request(1, "m"))
		assert.False(t, g.isDone())
		g.answer(1)
		assert.True(t, g.isDone())
	})
}

func cancelRequest(id string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":%s}}`, id)
}

func TestGate_CancelRequest(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		g := newGate(t, &client{})
		g.initialize(t)
		g.send(`{"jsonrpc":"2.0","id":"a-7","method":"m"}`, request(12, "m"))
		assert.Len(t, g.take(t), 2)

		ctx, cancel := context.WithCancel(t.Context())
		assert.True(t, g.startHandler(`"a-7"`, cancel))
		g.send(cancelRequest(` "a-7"`), cancelRequest("12"), cancelRequest("13"), cancelRequest("null"), `{"jsonrpc":"2.0","method":"$/cancelRequest"}`)
		assert.Empty(t, g.take(t))
		require.ErrorIs(t, ctx.Err(), context.Canceled)
		assert.True(t, g.endHandler(`"a-7"`))
		assert.False(t, g.startHandler("12", nil), "a request cancelled before its handler")
		assert.Empty(t, g.refusals(t))

		// A cancel ends with the answer of the request it named, and one that named no request does nothing.
		g.answer(12)
		g.send(request(12, "m"), request(13, "m"))
		assert.Len(t, g.take(t), 2)
		for _, id := range []string{"12", "13"} {
			assert.True(t, g.startHandler(id, nil))
			assert.False(t, g.endHandler(id))
		}
	})
}

// The gate itself answers the request the cancel names.
func TestGate_ACancelOfARefusedRequestEndsWithItsAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		g := newGate(t, &client{})
		g.initialize(t)
		g.block = make(chan struct{})
		g.send(request(6, "initialize"), request(7, "initialize"), cancelRequest("7"))
		synctest.Wait()
		for range 2 {
			g.block <- struct{}{}
		}
		assert.Len(t, g.refusals(t), 2)
		assert.True(t, g.startHandler("7", nil))
	})
}

// jrpc2 has a code of its own for a cancelled request.
func TestGate_GivesACancelledRequestTheProtocolsCode(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		g := newGate(t, &client{})
		for _, body := range []string{
			`{"jsonrpc":"2.0","id":3,"error":{"code":-32097,"message":"context canceled"}}`,
			`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"-32097"}}`,
			`{"jsonrpc":"2.0","id":-32097,"result":-32097}`,
		} {
			require.NoError(t, g.Send([]byte(body)))
		}
		synctest.Wait()
		assert.JSONEq(t, `{"jsonrpc":"2.0","id":3,"error":{"code":-32800,"message":"request cancelled"}}`, g.wrote[0])
		assert.Equal(t, []string{`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"-32097"}}`, `{"jsonrpc":"2.0","id":-32097,"result":-32097}`}, g.wrote[1:])
	})
}
