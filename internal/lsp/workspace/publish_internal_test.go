package workspace

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// The URIs of two entries and of a document both can find something in.
const (
	first  = "file:///first.yammm"
	second = "file:///second.yammm"
	shared = "file:///shared.yammm"
)

// recorder is a publisher and what it sent, by URI.
type recorder struct {
	publisher
	sends int
	last  map[string]protocol.PublishDiagnosticsParams
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{publisher: newPublisher(), last: make(map[string]protocol.PublishDiagnosticsParams)}
	r.notify = func(_ string, params any) {
		p, ok := params.(protocol.PublishDiagnosticsParams)
		require.True(t, ok)
		r.sends++
		r.last[p.URI] = p
	}
	return r
}

// found publishes that entry found messages in the document at uri and nothing else, with versions open.
func (r *recorder) found(entry, uri string, versions map[string]int, messages ...string) {
	c := contribution{uri: uri}
	for _, m := range messages {
		c.diags = append(c.diags, protocol.Diagnostic{Message: m})
	}
	r.publish(entry, map[sourceKey]contribution{{uri: uri}: c}, versions)
}

// shows returns the messages a URI was last sent.
func (r *recorder) shows(uri string) []string {
	var messages []string
	for _, d := range r.last[uri].Diagnostics {
		messages = append(messages, d.Message)
	}
	return messages
}

func TestPublisher_AURIIsSentWhatEveryEntryFoundInIt(t *testing.T) {
	t.Parallel()
	r := newRecorder(t)
	r.found(second, shared, nil, "common", "by the second")
	r.found(first, shared, nil, "by the first", "common")
	assert.Equal(t, []string{"by the first", "common", "by the second"}, r.shows(shared))
	r.publish(first, nil, nil)
	assert.Equal(t, []string{"common", "by the second"}, r.shows(shared))
	r.publish(second, nil, nil)
	assert.Empty(t, r.shows(shared))
	assert.NotNil(t, r.last[shared].Diagnostics, "a client clears nothing at a null")
}

func TestPublisher_TheSameDiagnosticsAreNotSentAgain(t *testing.T) {
	t.Parallel()
	r := newRecorder(t)
	r.found(first, shared, nil, "a")
	r.found(first, shared, nil, "a")
	r.found(second, shared, nil, "a")
	assert.Equal(t, 1, r.sends)
	r.found(second, shared, nil, "b")
	assert.Equal(t, 2, r.sends)
}

// A file published under the server's spelling moves to the client's once the client opens it.
func TestPublisher_ASourceMovedToAnotherURIClearsTheOld(t *testing.T) {
	t.Parallel()
	r := newRecorder(t)
	key := sourceKey{id: yammmtest.Must(location.NewSourceID("test://a$b.yammm"))}
	for _, uri := range []string{"file:///a$b.yammm", "file:///a%24b.yammm"} {
		r.publish(first, map[sourceKey]contribution{key: {uri: uri, diags: []protocol.Diagnostic{{Message: "a"}}}}, nil)
	}
	assert.Empty(t, r.shows("file:///a$b.yammm"))
	assert.Equal(t, []string{"a"}, r.shows("file:///a%24b.yammm"))
}

// A document opened again is sent what it was last sent.
func TestPublisher_ClosedForgetsWhatAURIWasSent(t *testing.T) {
	t.Parallel()
	r := newRecorder(t)
	r.found(first, first, nil, "a")
	r.closed(first, nil)
	assert.Empty(t, r.shows(first))
	r.found(first, first, nil)
	assert.Equal(t, 3, r.sends, "nothing found after a close")
	r.found(first, first, nil, "a")
	assert.Equal(t, []string{"a"}, r.shows(first))
}

// A version is sent only when everything found in the document was found in it.
func TestPublisher_TheVersionSent(t *testing.T) {
	t.Parallel()
	one, two := map[string]int{shared: 1}, map[string]int{shared: 2}
	version := func(v protocol.Integer) *protocol.Integer { return &v }
	r := newRecorder(t)
	r.found(shared, shared, nil, "a")
	assert.Nil(t, r.last[shared].Version, "a document not open")
	r.found(shared, shared, one, "b")
	assert.Equal(t, version(1), r.last[shared].Version)
	r.found(first, shared, two, "c")
	assert.Nil(t, r.last[shared].Version, "two versions")
	r.found(shared, shared, two, "d")
	assert.Equal(t, version(2), r.last[shared].Version)

	// The document opens again under the version of the text that first read.
	r.closed(shared, nil)
	assert.Nil(t, r.last[shared].Version, "a closed document")
	r.found(shared, shared, two, "e")
	assert.Equal(t, []string{"c", "e"}, r.shows(shared))
	assert.Nil(t, r.last[shared].Version, "the closed text's version")
}

// The client gets the diagnostics once there is one.
func TestPublisher_ADroppedSendIsNotRecorded(t *testing.T) {
	t.Parallel()
	r := newRecorder(t)
	notify := r.notify
	r.notify = nil
	r.found(first, shared, nil, "a")
	r.notify = notify
	r.found(first, shared, nil, "a")
	assert.Equal(t, 1, r.sends)
}
