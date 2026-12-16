package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/channel"
)

// drainWait bounds the wait from the end of the input for the answers the session still owes. A client that
// stopped reading holds the server's write past it.
const drainWait = 5 * time.Second

// readAhead and maxReplies bound what the gate holds for jrpc2 and for its own writer. Past either, the read
// waits.
const (
	readAhead  = 64 << 20
	maxReplies = 1024
)

// serverNotInitialized is the protocol's code for a request before initialize, and requestCancelled its code
// for a request the client cancelled.
const (
	serverNotInitialized jrpc2.Code = -32002
	requestCancelledCode jrpc2.Code = -32800
)

// ErrExitWithoutShutdown is what [Server.RunStdio] returns when the client sent exit before shutdown, which
// the protocol answers with exit code 1.
var ErrExitWithoutShutdown = errors.New("the client sent exit before shutdown")

// sessionState is the protocol's lifecycle. The session is initializing from initialize's arrival until its
// answer is written, and the gate reads no message meanwhile, so the next is judged against initialize's
// outcome.
type sessionState int

const (
	uninitialized sessionState = iota
	initializing
	initialized
	shutDown
)

// stoppableChannel is the session gate between the framing and jrpc2, with the package doc's Lifecycle rules.
// It judges each message at its arrival, since jrpc2 runs handlers concurrently and drops queued requests at
// the input's end.
type stoppableChannel struct {
	ch     channel.Channel
	logger *slog.Logger

	// writer is a lock of one slot that orders the writes, so answers under one ID are written in order. A
	// sync.Mutex is no durable block for testing/synctest.
	writer chan struct{}

	mu      sync.Mutex
	state   sessionState
	queue   []frame             // messages for jrpc2, in arrival order
	queued  int                 // the bytes queue holds
	replies []refusal           // the gate's own responses, in arrival order
	writing bool                // a reply is being written
	broken  bool                // a reply's write failed, so no later reply is queued
	pending map[string]int      // IDs of messages jrpc2 took, until their answer is written
	calls   map[string]struct{} // IDs of the server's own requests, until the client answers
	initID  string              // initialize's ID while the session is initializing
	open    map[string]struct{} // IDs of messages whose answer is not yet being written
	// cancelled holds each open ID a $/cancelRequest named, and running the cancel of each running handler.
	cancelled map[string]bool
	running   map[string]context.CancelFunc
	end       error // the final error Recv returns once the session drained
	isEnded   bool
	isDone    bool // drained, or past drainWait
	noShut    bool // exit arrived before shutdown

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

// refusal is one of the gate's own responses, and the ID it holds open until it is written, or "".
type refusal struct {
	bits []byte
	hold string
}

// frame is one message for jrpc2.
type frame struct {
	bits []byte
	id   string // the ID jrpc2 answers the message under, or ""
}

func newStoppableChannel(ch channel.Channel, logger *slog.Logger) *stoppableChannel {
	c := &stoppableChannel{
		ch:        ch,
		logger:    logger,
		pending:   map[string]int{},
		calls:     map[string]struct{}{},
		open:      map[string]struct{}{},
		cancelled: map[string]bool{},
		running:   map[string]context.CancelFunc{},
		arrived:   make(chan struct{}, 1),
		replied:   make(chan struct{}, 1),
		answered:  make(chan struct{}, 1),
		room:      make(chan struct{}, 1),
		writer:    make(chan struct{}, 1),
		ended:     make(chan struct{}),
		done:      make(chan struct{}),
		expired:   make(chan struct{}),
		stopped:   make(chan struct{}),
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

// read admits messages until the input ends. A message whose read returns after stop is dropped.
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

// awaitRoom waits until the gate may read another message, never while the session is initializing, and
// reports false once the input ended.
func (c *stoppableChannel) awaitRoom() bool {
	for {
		c.mu.Lock()
		ended, full := c.isEnded, c.queued >= readAhead || len(c.replies) >= maxReplies || c.state == initializing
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

// envelope is what the gate reads of jrpc2's own output.
type envelope struct {
	ID     json.RawMessage `json:"id"`
	Method *string         `json:"method"`
	Error  json.RawMessage `json:"error"`
}

// parseOne reads bits with the parse jrpc2's server runs on each message, and returns the one message they
// hold. A batch, or a body that is no JSON value, holds none.
func parseOne(bits []byte) (*jrpc2.ParsedRequest, bool) {
	msgs, err := jrpc2.ParseRequests(bits)
	if err != nil || len(msgs) != 1 || msgs[0].Batch {
		return nil, false
	}
	return msgs[0], true
}

// isBatch reports whether bits are a JSON-RPC batch. jrpc2 answers a body that is no JSON with ParseError,
// whatever its first byte.
func isBatch(bits []byte) bool {
	return firstByte(bits) == '[' && json.Valid(bits)
}

// isCall reports whether jrpc2 runs a handler for m. Its ID is "" for a notification.
func isCall(m *jrpc2.ParsedRequest) bool {
	return m.Error == nil && m.Method != ""
}

// isResponse reports whether jrpc2 reads bits, a JSON object, as a response: one with a result, an error other
// than null, or no method that is a non-empty string.
func isResponse(bits []byte) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(bits, &m) != nil {
		return false
	}
	var method string
	_ = json.Unmarshal(m["method"], &method) //nolint:errcheck // a method that is no string is empty, as in jrpc2
	var e *jrpc2.Error
	_ = json.Unmarshal(m["error"], &e) //nolint:errcheck // a failed decode leaves e allocated, as in jrpc2
	_, result := m["result"]
	return method == "" || e != nil || result
}

// admit judges one message and reports whether the input goes on.
func (c *stoppableChannel) admit(bits []byte) bool {
	if isBatch(bits) {
		c.reply("", jrpc2.InvalidRequest, "the Language Server Protocol sends one message a frame, never a batch")
		return true
	}
	m, ok := parseOne(bits)
	switch {
	case !ok || !isCall(m) && m.ID == "":
		// jrpc2 answers a body it cannot read under a null ID, if at all, and the body moves no state.
		c.forward(frame{bits: bits})
	case isResponse(bits) && c.answersCall(m.ID):
		// jrpc2 hands the answer to the server's waiting call and writes nothing.
		c.forward(frame{bits: bits})
	case !isCall(m):
		// jrpc2 answers a message it refuses, and a response, under its ID. Neither moves the state.
		c.refused(m.ID, bits)
	case m.ID == "":
		return c.notification(m.Method, bits)
	default:
		c.request(m.Method, m.ID, bits)
	}
	return true
}

// refused forwards a message jrpc2 answers with an error under id, and holds id open until that answer,
// unless a message under id is open.
func (c *stoppableChannel) refused(id string, bits []byte) {
	c.mu.Lock()
	_, dup := c.open[id]
	if !dup {
		c.open[id] = struct{}{}
	}
	c.mu.Unlock()
	if dup {
		c.reply(id, jrpc2.InvalidRequest, idInUse)
		return
	}
	c.forward(frame{bits: bits, id: id})
}

func (c *stoppableChannel) notification(method string, bits []byte) bool {
	c.mu.Lock()
	state := c.state
	c.mu.Unlock()
	switch {
	case method == "exit":
		c.endInput(io.EOF, state != shutDown, false)
		return false
	case method == "initialize" || method == "shutdown":
		// The protocol sends both as requests only, and as a notification each would run its handler outside
		// the lifecycle.
		c.logger.Debug("notification dropped", slog.String("method", method), slog.Int("state", int(state)))
	case state == initialized && method == "$/cancelRequest":
		c.cancelRequest(bits)
	case state == initialized:
		c.forward(frame{bits: bits})
	default:
		// The protocol drops a notification before initialize, and a client that sent shutdown will exit.
		c.logger.Debug("notification dropped", slog.String("method", method), slog.Int("state", int(state)))
	}
	return true
}

// cancelRequest cancels the open request a $/cancelRequest names: its handler's context if it runs, and its
// handler before it starts if it does not. It never waits for jrpc2, so the input goes on.
func (c *stoppableChannel) cancelRequest(bits []byte) {
	var msg struct {
		Params struct {
			ID json.RawMessage `json:"id"`
		} `json:"params"`
	}
	if json.Unmarshal(bits, &msg) != nil || isNullID(msg.Params.ID) {
		return
	}
	id := compactID(msg.Params.ID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, open := c.open[id]; !open {
		return
	}
	c.cancelled[id] = true
	if cancel := c.running[id]; cancel != nil {
		cancel()
	}
}

// startHandler records cancel as the cancel of request id's handler, and reports false when a $/cancelRequest
// named id first.
func (c *stoppableChannel) startHandler(id string, cancel context.CancelFunc) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancelled[id] {
		return false
	}
	c.running[id] = cancel
	return true
}

// endHandler forgets request id's handler, and reports whether a $/cancelRequest named id.
func (c *stoppableChannel) endHandler(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.running, id)
	return c.cancelled[id]
}

// request draws the gate's refusal, or goes to jrpc2.
func (c *stoppableChannel) request(method, id string, bits []byte) {
	if code, msg := c.judge(method, id); msg != "" {
		c.reply(id, code, msg)
		return
	}
	c.forward(frame{bits: bits, id: id})
}

const idInUse = "the request ID is in use by a message not yet answered"

// judge moves the session's state for a request and returns the refusal it draws, or an empty msg when it
// goes to jrpc2. An ID still open is refused and moves no state, since jrpc2 would refuse it too without
// running a handler.
func (c *stoppableChannel) judge(method, id string) (code jrpc2.Code, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, dup := c.open[id]; dup {
		return jrpc2.InvalidRequest, idInUse
	}
	switch {
	case c.state == shutDown:
		return jrpc2.InvalidRequest, "the server has shut down"
	case method == "initialize" && c.state != uninitialized:
		return jrpc2.InvalidRequest, "initialize may be sent once"
	case method == "initialize":
		c.state, c.initID = initializing, id
	case c.state != initialized:
		return serverNotInitialized, "the server is not initialized"
	case method == "shutdown":
		c.state = shutDown
	}
	c.open[id] = struct{}{}
	return 0, ""
}

// refuse answers a message the framing read whole and the session refuses, a batch or a message with an ID,
// and drops anything else. The client's answer to a request the server sent is not answered: that request
// fails with the refusal.
func (c *stoppableChannel) refuse(bits []byte, code jrpc2.Code, msg string) {
	if isBatch(bits) {
		c.reply("", code, msg)
		return
	}
	m, ok := parseOne(bits)
	switch {
	case !ok || m.ID == "":
		c.logger.Debug("message dropped", slog.String("reason", msg))
	case isResponse(bits) && c.answersCall(m.ID):
		c.failCall(m.ID, code, msg)
	default:
		c.reply(m.ID, code, msg)
	}
}

// failCall hands jrpc2 an error answer to the server's request id, which jrpc2 gives that request and does not
// answer.
func (c *stoppableChannel) failCall(id string, code jrpc2.Code, msg string) {
	bits, err := encodeError(id, code, msg)
	if err != nil {
		c.logger.Error("encode a failed call's answer", slog.Any("error", err))
		return
	}
	c.forward(frame{bits: bits})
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

// encodeError returns an error response under id, "" for a null ID.
func encodeError(id string, code jrpc2.Code, msg string) ([]byte, error) {
	raw := json.RawMessage("null")
	if id != "" {
		raw = json.RawMessage(id)
	}
	return json.Marshal(errorResponse{JSONRPC: "2.0", ID: raw, Error: &jrpc2.Error{Code: code, Message: msg}}) //nolint:wrapcheck // the caller logs it
}

// reply queues the gate's refusal under id, "" for a null ID. The refusal holds id open until it is written,
// unless a message under id holds it already.
func (c *stoppableChannel) reply(id string, code jrpc2.Code, msg string) {
	bits, err := encodeError(id, code, msg)
	if err != nil {
		c.logger.Error("encode a refusal", slog.Any("error", err))
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken {
		return
	}
	r := refusal{bits: bits}
	if _, held := c.open[id]; id != "" && !held {
		c.open[id] = struct{}{}
		r.hold = id
	}
	c.replies = append(c.replies, r)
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

		c.writer <- struct{}{}
		c.mu.Lock()
		delete(c.open, next.hold)
		delete(c.cancelled, next.hold)
		c.mu.Unlock()
		err := c.write(next.bits)
		<-c.writer

		c.mu.Lock()
		c.writing = false
		if err != nil {
			c.replies, c.broken = nil, true
		}
		c.mu.Unlock()
		c.checkDrained()
		if err != nil {
			<-c.done
			return
		}
	}
}

// write sends bits to the client. A failure is the client's disconnect and ends the input, which the client can
// hold open after it stopped taking output.
func (c *stoppableChannel) write(bits []byte) error {
	err := c.ch.Send(bits)
	if err != nil {
		c.logger.Debug("the client takes no more output", slog.Any("error", err))
		c.endInput(io.EOF, false, true)
	}
	return err //nolint:wrapcheck // the framing's own write error
}

// endInput records the input's end: err is what Recv returns once the session drained, noShut reports an exit
// before shutdown, and drop discards what jrpc2 has not taken. Only the first call sets err and noShut.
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

// checkDrained finishes the session once the input ended and every message it took is answered.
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

// fail ends the input with err and forwards nothing more. The session still waits for the requests jrpc2
// holds.
func (c *stoppableChannel) fail(err error) {
	c.endInput(err, false, true)
}

// stop ends the input with [io.EOF] and forwards nothing more. The session still waits for the requests jrpc2
// holds.
func (c *stoppableChannel) stop() {
	c.stopOnce.Do(func() {
		close(c.stopped)
		c.endInput(io.EOF, false, true)
	})
}

// Recv returns the next message for jrpc2. Once the session drained or drainWait passed, it returns the
// input's final error: [io.EOF] at its end, at exit and after stop.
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

// Send writes jrpc2's message and counts each response it carries as an answer. A response's ID leaves the
// open set before the write, so a client that reuses it once answered is not refused.
func (c *stoppableChannel) Send(msg []byte) error {
	msg = requestCancelled(msg)
	resps, calls := outgoing(msg)
	ids := make([]string, len(resps))
	c.writer <- struct{}{}
	c.mu.Lock()
	for _, id := range calls {
		c.calls[id] = struct{}{}
	}
	for i, r := range resps {
		ids[i] = r.id
		delete(c.open, r.id)
		delete(c.cancelled, r.id)
	}
	c.mu.Unlock()
	err := c.write(msg)
	<-c.writer
	c.endInitializing(resps)
	c.settle(ids)
	return err
}

// requestCancelled gives a response jrpc2 marks cancelled the protocol's code, RequestCancelled.
func requestCancelled(msg []byte) []byte {
	if !bytes.Contains(msg, []byte(strconv.Itoa(int(jrpc2.Cancelled)))) {
		return msg
	}
	var resp map[string]json.RawMessage
	var e map[string]json.RawMessage
	if json.Unmarshal(msg, &resp) != nil || json.Unmarshal(resp["error"], &e) != nil {
		return msg
	}
	var code jrpc2.Code
	if json.Unmarshal(e["code"], &code) != nil || code != jrpc2.Cancelled {
		return msg
	}
	e["code"] = json.RawMessage(strconv.Itoa(int(requestCancelledCode)))
	e["message"] = json.RawMessage(`"request cancelled"`)
	var err error
	if resp["error"], err = json.Marshal(e); err != nil {
		return msg
	}
	out, err := json.Marshal(resp)
	if err != nil {
		return msg
	}
	return out
}

// endInitializing ends initializing once initialize's answer is written, and an error returns the session to
// uninitialized. The answer is found by its ID, since a message jrpc2 refused before initialize can be
// answered first.
func (c *stoppableChannel) endInitializing(resps []response) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range resps {
		if r.id != c.initID {
			continue
		}
		c.state, c.initID = initialized, ""
		if r.failed {
			c.state = uninitialized
		}
		wake(c.room)
		return
	}
}

// response is one response jrpc2's message carries: its ID, compacted, and whether it is an error.
type response struct {
	id     string
	failed bool
}

// outgoing returns the responses jrpc2's message carries, and the IDs of the requests it carries.
func outgoing(msg []byte) (resps []response, calls []string) {
	var one envelope
	var many []envelope
	if json.Unmarshal(msg, &one) == nil {
		many = []envelope{one}
	} else if json.Unmarshal(msg, &many) != nil {
		return nil, nil
	}
	for _, env := range many {
		switch {
		case isNullID(env.ID):
		case env.Method == nil:
			resps = append(resps, response{id: compactID(env.ID), failed: len(env.Error) > 0 && string(env.Error) != "null"})
		default:
			calls = append(calls, compactID(env.ID))
		}
	}
	return resps, calls
}

// answersCall reports whether id is that of a request the server sent and the client has not answered, and
// forgets it.
func (c *stoppableChannel) answersCall(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.calls[id]
	delete(c.calls, id)
	return ok
}

func (c *stoppableChannel) settle(ids []string) {
	c.mu.Lock()
	for _, id := range ids {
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

// firstByte returns the first byte of data that is not JSON whitespace, or 0.
func firstByte(data []byte) byte {
	if trimmed := bytes.TrimLeft(data, " \t\r\n"); len(trimmed) > 0 {
		return trimmed[0]
	}
	return 0
}

// compactID spells an ID as jrpc2 writes it back, so a request and its response meet under one key.
func compactID(id json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, id) != nil {
		return string(id)
	}
	return b.String()
}
