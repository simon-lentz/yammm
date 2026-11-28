package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/channel"
)

// drainWait bounds the wait from the end of the input for the answers the session
// still owes. A client that stopped reading holds the server's write past it.
const drainWait = 5 * time.Second

// readAhead and maxReplies bound what the gate holds for jrpc2 and for its own
// writer; past either, the read waits.
const (
	readAhead  = 64 << 20
	maxReplies = 1024
)

// serverNotInitialized is the protocol's code for a request before initialize.
const serverNotInitialized jrpc2.Code = -32002

// ErrExitWithoutShutdown is what [Server.RunStdio] returns when the client sent
// exit before shutdown, which the protocol answers with exit code 1.
var ErrExitWithoutShutdown = errors.New("the client sent exit before shutdown")

// sessionState is the protocol's lifecycle as the messages' arrival order and
// initialize's answer set it.
type sessionState int

const (
	uninitialized sessionState = iota
	initialized
	shutDown
)

// stoppableChannel is the session gate between the framing and jrpc2, with the
// rules the package documentation's "# Lifecycle" states. It judges each message
// at its arrival, since jrpc2 runs handlers concurrently and drops queued requests
// at the input's end.
type stoppableChannel struct {
	ch     channel.Channel
	logger *slog.Logger

	mu      sync.Mutex
	state   sessionState
	initID  string         // the ID of an initialize not yet answered, compacted
	queue   []frame        // messages for jrpc2, in arrival order
	queued  int            // the bytes queue holds
	replies [][]byte       // the gate's own responses, in arrival order
	writing bool           // a reply is being written
	pending map[string]int // forwarded request IDs not yet answered
	end     error          // the final error Recv returns once the session drained
	isEnded bool
	isDone  bool // drained, or past drainWait
	noShut  bool // exit arrived before shutdown

	arrived  chan struct{} // the queue grew or the input ended
	replied  chan struct{} // a reply was queued or the input ended
	answered chan struct{} // the session may have drained
	room     chan struct{} // the queue or the replies shrank
	ended    chan struct{} // closed when the input ends
	done     chan struct{} // closed when the session drained or drainWait passed
	expired  chan struct{} // closed when drainWait passed after the input's end
	stopped  chan struct{} // closed by stop
	stopOnce sync.Once
}

// frame is one message for jrpc2, or the input's final error.
type frame struct {
	bits []byte
	id   string // a request's ID, compacted; "" for anything else
}

func newStoppableChannel(ch channel.Channel, logger *slog.Logger) *stoppableChannel {
	c := &stoppableChannel{
		ch:       ch,
		logger:   logger,
		pending:  map[string]int{},
		arrived:  make(chan struct{}, 1),
		replied:  make(chan struct{}, 1),
		answered: make(chan struct{}, 1),
		room:     make(chan struct{}, 1),
		ended:    make(chan struct{}),
		done:     make(chan struct{}),
		expired:  make(chan struct{}),
		stopped:  make(chan struct{}),
	}
	go c.read()
	go c.writeReplies()
	return c
}

func wake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// read admits messages until the input ends. A read that returns after stop is
// dropped.
func (c *stoppableChannel) read() {
	for c.awaitRoom() {
		bits, err := c.ch.Recv()
		select {
		case <-c.stopped:
			return
		default:
		}
		if ce, ok := errors.AsType[*charsetError](err); ok {
			c.refuse(bits, jrpc2.InvalidRequest, ce.Error())
			continue
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.logger.Error("the input's framing ended the session", slog.Any("error", err))
			}
			c.endInput(err, false, false)
			return
		}
		if !c.admit(slices.Clone(bits)) {
			return
		}
	}
}

// awaitRoom waits until the gate may read another message, and reports false once
// the input ended.
func (c *stoppableChannel) awaitRoom() bool {
	for {
		c.mu.Lock()
		ended, full := c.isEnded, c.queued >= readAhead || len(c.replies) >= maxReplies
		c.mu.Unlock()
		switch {
		case ended:
			return false
		case !full:
			return true
		}
		select {
		case <-c.room:
		case <-c.ended:
		}
	}
}

// envelope is what the gate reads of a message.
type envelope struct {
	ID     json.RawMessage `json:"id"`
	Method *string         `json:"method"`
}

// call is a message jrpc2 runs a handler for: a request when id is set, a
// notification otherwise.
type call struct {
	method string
	id     json.RawMessage
}

// parseCall reads bits by jrpc2 v1.3.6's rules (jmessage.parseJSON) and reports
// whether jrpc2 would run a handler for them: version "2.0", a method, an ID that
// is null, a string or a number, parameters that are null, an array or an object,
// and no other member.
func parseCall(bits []byte) (call, bool) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(bits, &obj) != nil {
		return call{}, false
	}
	var m call
	var version string
	for key, val := range obj {
		switch key {
		case "jsonrpc":
			if json.Unmarshal(val, &version) != nil {
				return call{}, false
			}
		case "id":
			if !isNullID(val) {
				if !validID(val) {
					return call{}, false
				}
				m.id = val
			}
		case "method":
			if json.Unmarshal(val, &m.method) != nil {
				return call{}, false
			}
		case "params":
			if first := firstByte(val); !isNullID(val) && first != '[' && first != '{' {
				return call{}, false
			}
		default:
			return call{}, false
		}
	}
	return m, version == "2.0" && m.method != ""
}

// admit judges one message and reports whether the input goes on.
func (c *stoppableChannel) admit(bits []byte) bool {
	if firstByte(bits) == '[' {
		c.reply(nil, jrpc2.InvalidRequest, "the Language Server Protocol sends one message a frame, never a batch")
		return true
	}
	m, ok := parseCall(bits)
	if !ok {
		// jrpc2 answers a message it refuses, and takes a response for its own;
		// neither moves the session's state.
		c.forward(frame{bits: bits})
		return true
	}
	if m.id == nil {
		return c.notification(m.method, bits)
	}
	c.request(m.method, compactID(m.id), bits)
	return true
}

func (c *stoppableChannel) notification(method string, bits []byte) bool {
	c.mu.Lock()
	state := c.state
	c.mu.Unlock()
	switch {
	case method == "exit":
		c.endInput(io.EOF, state != shutDown, false)
		return false
	case state == initialized:
		c.forward(frame{bits: bits})
	default:
		// The protocol drops a notification before initialize; after shutdown
		// nothing a handler does reaches a client that will exit.
		c.logger.Debug("notification dropped", slog.String("method", method), slog.Int("state", int(state)))
	}
	return true
}

func (c *stoppableChannel) request(method, id string, bits []byte) {
	c.mu.Lock()
	state := c.state
	switch {
	case state == uninitialized && method == "initialize":
		c.state, c.initID = initialized, id
	case state == initialized && method == "shutdown":
		c.state = shutDown
	}
	c.mu.Unlock()
	switch {
	case state == uninitialized && method != "initialize":
		c.reply(json.RawMessage(id), serverNotInitialized, "the server is not initialized")
	case state == initialized && method == "initialize":
		c.reply(json.RawMessage(id), jrpc2.InvalidRequest, "initialize may be sent once")
	case state == shutDown:
		c.reply(json.RawMessage(id), jrpc2.InvalidRequest, "the server has shut down")
	default:
		c.forward(frame{bits: bits, id: id})
	}
}

// refuse answers a message the framing read whole and the session refuses: a
// request draws an error, and anything else is dropped.
func (c *stoppableChannel) refuse(bits []byte, code jrpc2.Code, msg string) {
	var env envelope
	if json.Unmarshal(bits, &env) == nil && env.Method != nil && !isNullID(env.ID) && validID(env.ID) {
		c.reply(json.RawMessage(compactID(env.ID)), code, msg)
		return
	}
	c.logger.Debug("message dropped", slog.String("reason", msg))
}

func (c *stoppableChannel) forward(f frame) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isEnded {
		return
	}
	c.queue = append(c.queue, f)
	c.queued += len(f.bits)
	wake(c.arrived)
}

type errorResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   *jrpc2.Error    `json:"error"`
}

func (c *stoppableChannel) reply(id json.RawMessage, code jrpc2.Code, msg string) {
	if id == nil {
		id = json.RawMessage("null")
	}
	bits, err := json.Marshal(errorResponse{JSONRPC: "2.0", ID: id, Error: &jrpc2.Error{Code: code, Message: msg}})
	if err != nil {
		c.logger.Error("encode a refusal", slog.Any("error", err))
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.replies = append(c.replies, bits)
	wake(c.replied)
}

// writeReplies writes the gate's responses until the session is done.
func (c *stoppableChannel) writeReplies() {
	for {
		c.mu.Lock()
		if len(c.replies) == 0 {
			c.mu.Unlock()
			select {
			case <-c.replied:
				continue
			case <-c.done:
				return
			}
		}
		next := c.replies[0]
		c.replies = c.replies[1:]
		c.writing = true
		c.mu.Unlock()
		wake(c.room)

		err := c.ch.Send(next)

		c.mu.Lock()
		c.writing = false
		if err != nil {
			c.replies = nil
		}
		c.mu.Unlock()
		c.checkDrained()
		if err != nil {
			c.logger.Debug("a refusal could not be written", slog.Any("error", err))
			<-c.done
			return
		}
	}
}

// endInput records the input's end: err is what Recv returns once the session
// drained, noShut reports an exit before shutdown, and drop discards what jrpc2
// has not taken. Only the first call sets err and noShut; drop counts at any call.
func (c *stoppableChannel) endInput(err error, noShut, drop bool) {
	c.mu.Lock()
	if drop {
		c.queue, c.queued = nil, 0
	}
	if c.isEnded {
		c.mu.Unlock()
		return
	}
	c.isEnded = true
	c.end = err
	c.noShut = noShut
	c.mu.Unlock()
	close(c.ended)
	time.AfterFunc(drainWait, func() {
		close(c.expired)
		c.finish()
	})
	wake(c.arrived)
	wake(c.replied)
	c.checkDrained()
}

// checkDrained finishes the session once the input ended and every message it
// took is answered.
func (c *stoppableChannel) checkDrained() {
	c.mu.Lock()
	drained := c.isEnded && len(c.queue) == 0 && len(c.pending) == 0 && len(c.replies) == 0 && !c.writing
	c.mu.Unlock()
	if drained {
		c.finish()
	}
}

func (c *stoppableChannel) finish() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.isDone {
		c.isDone = true
		close(c.done)
	}
}

// stop ends the input with [io.EOF] and forwards nothing more; the requests jrpc2
// already holds keep the drain.
func (c *stoppableChannel) stop() {
	c.stopOnce.Do(func() {
		close(c.stopped)
		c.endInput(io.EOF, false, true)
	})
}

// Recv returns the next message for jrpc2. Once the input ended and the session
// drained, or drainWait passed, it returns the input's final error: [io.EOF] at
// its end, at exit and after stop.
func (c *stoppableChannel) Recv() ([]byte, error) {
	for {
		c.mu.Lock()
		if c.isDone {
			err := c.end
			c.mu.Unlock()
			return nil, err
		}
		if len(c.queue) > 0 {
			f := c.queue[0]
			c.queue = c.queue[1:]
			c.queued -= len(f.bits)
			if f.id != "" {
				c.pending[f.id]++
			}
			c.mu.Unlock()
			wake(c.room)
			return f.bits, nil
		}
		ended := c.isEnded
		c.mu.Unlock()
		if ended {
			c.checkDrained()
			select {
			case <-c.done:
			case <-c.answered:
			}
			continue
		}
		select {
		case <-c.arrived:
		case <-c.done:
		}
	}
}

// Send writes jrpc2's message and counts each response it carries as an answer.
func (c *stoppableChannel) Send(msg []byte) error {
	c.answerInitialize(msg)
	err := c.ch.Send(msg)
	c.settle(msg)
	return err //nolint:wrapcheck // the framing's own write error
}

// answerInitialize returns the session to uninitialized when msg answers its
// initialize with an error, so the client may send initialize again, as the
// protocol's InitializeError.retry allows. It runs before the write, so the
// client's next message meets the state the answer made.
func (c *stoppableChannel) answerInitialize(msg []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.initID == "" {
		return
	}
	var r struct {
		ID     json.RawMessage `json:"id"`
		Method *string         `json:"method"`
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal(msg, &r) != nil || r.Method != nil || isNullID(r.ID) || compactID(r.ID) != c.initID {
		return
	}
	if !isNullID(r.Error) && c.state == initialized {
		c.state = uninitialized
	}
	c.initID = ""
}

func (c *stoppableChannel) settle(msg []byte) {
	var one envelope
	var many []envelope
	if json.Unmarshal(msg, &one) == nil {
		many = []envelope{one}
	} else if json.Unmarshal(msg, &many) != nil {
		return
	}
	c.mu.Lock()
	for _, env := range many {
		if env.Method != nil || isNullID(env.ID) {
			continue
		}
		id := compactID(env.ID)
		if c.pending[id]--; c.pending[id] <= 0 {
			delete(c.pending, id)
		}
	}
	c.mu.Unlock()
	wake(c.answered)
	c.checkDrained()
}

// Close closes the framing's output.
func (c *stoppableChannel) Close() error {
	return c.ch.Close() //nolint:wrapcheck // the framing's own close error
}

// exitedWithoutShutdown reports whether the session ended at an exit that came
// before shutdown.
func (c *stoppableChannel) exitedWithoutShutdown() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.noShut
}

// inputErr returns the input's final error unless the input ended cleanly.
func (c *stoppableChannel) inputErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.isEnded || errors.Is(c.end, io.EOF) {
		return nil
	}
	return c.end
}

func isNullID(id json.RawMessage) bool {
	return len(id) == 0 || bytes.Equal(bytes.TrimSpace(id), []byte("null"))
}

// validID reports whether a non-null ID is one jrpc2 echoes: a string or a number.
func validID(id json.RawMessage) bool {
	first := firstByte(id)
	return first == '"' || first == '-' || (first >= '0' && first <= '9')
}

// firstByte returns the first byte of data that is not JSON whitespace, or 0.
func firstByte(data []byte) byte {
	if trimmed := bytes.TrimLeft(data, " \t\r\n"); len(trimmed) > 0 {
		return trimmed[0]
	}
	return 0
}

// compactID spells an ID as jrpc2 writes it back, so a request and its response
// meet under one key.
func compactID(id json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, id) != nil {
		return string(id)
	}
	return b.String()
}
