package workspace

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// sent records each publication a publisher sends.
type sent struct {
	uri     string
	version *protocol.Integer
	diags   []string
}

func recordingPublisher() (*publisher, *[]sent) {
	p := newPublisher()
	var out []sent
	p.notify = func(_ string, params any) {
		pp := params.(protocol.PublishDiagnosticsParams)
		s := sent{uri: pp.URI, version: pp.Version}
		for _, d := range pp.Diagnostics {
			s.diags = append(s.diags, d.Message)
		}
		out = append(out, s)
	}
	return &p, &out
}

func found(uri string, messages ...string) contribution {
	c := contribution{uri: uri}
	for _, m := range messages {
		c.diags = append(c.diags, protocol.Diagnostic{Message: m})
	}
	return c
}

// lastSent returns what uri was last sent, failing the test when it was sent nothing.
func lastSent(t *testing.T, out []sent, uri string) sent {
	t.Helper()
	for _, s := range slices.Backward(out) {
		if s.uri == uri {
			return s
		}
	}
	t.Fatalf("%s was sent nothing", uri)
	return sent{}
}

// Two entries find errors in one source. One that stops finding them leaves the other's.
func TestPublisher_AURIIsSentTheUnionOfItsSources(t *testing.T) {
	t.Parallel()
	p, out := recordingPublisher()
	lib := sourceKey{uri: "file:///lib.yammm"}
	p.publish("file:///m1.yammm", map[sourceKey]contribution{lib: found(lib.uri, "from m1")}, nil)
	p.publish("file:///m2.yammm", map[sourceKey]contribution{lib: found(lib.uri, "from m2")}, nil)
	assert.Equal(t, []string{"from m1", "from m2"}, lastSent(t, *out, lib.uri).diags)

	p.publish("file:///m1.yammm", nil, nil)
	assert.Equal(t, []string{"from m2"}, lastSent(t, *out, lib.uri).diags)
}

func TestPublisher_TwoEntriesFindingOneDiagnosticSendItOnce(t *testing.T) {
	t.Parallel()
	p, out := recordingPublisher()
	lib := sourceKey{uri: "file:///lib.yammm"}
	p.publish("file:///m1.yammm", map[sourceKey]contribution{lib: found(lib.uri, "same")}, nil)
	p.publish("file:///m2.yammm", map[sourceKey]contribution{lib: found(lib.uri, "same")}, nil)
	assert.Equal(t, []string{"same"}, lastSent(t, *out, lib.uri).diags)
	assert.Len(t, *out, 1, "the union did not change, so nothing more is sent")
}

// A source published under the server's spelling of a closed file moves to the client's spelling once the
// client opens it, and the old URI is cleared.
func TestPublisher_ASourceMovedToAnotherURIClearsTheOld(t *testing.T) {
	t.Parallel()
	p, out := recordingPublisher()
	key := sourceKey{id: yammmtest.Must(location.NewSourceID("test://a$b.yammm"))}
	raw, escaped := "file:///w/a$b.yammm", "file:///w/a%24b.yammm"
	p.publish("file:///m.yammm", map[sourceKey]contribution{key: found(raw, "e")}, nil)
	p.publish("file:///m.yammm", map[sourceKey]contribution{key: found(escaped, "e")}, nil)
	assert.Empty(t, lastSent(t, *out, raw).diags)
	assert.Equal(t, []string{"e"}, lastSent(t, *out, escaped).diags)
}

// A closed entry's diagnostics are cleared, and the URI opened again is sent what it holds though it is what
// it was last sent.
func TestPublisher_ClosedForgetsWhatTheEntryFoundAndWhatItsURIWasSent(t *testing.T) {
	t.Parallel()
	p, out := recordingPublisher()
	m := sourceKey{uri: "file:///m.yammm"}
	p.publish(m.uri, map[sourceKey]contribution{m: found(m.uri, "e")}, nil)
	p.closed(m.uri, nil)
	assert.Empty(t, lastSent(t, *out, m.uri).diags)
	assert.NotContains(t, p.sent, m.uri, "a closed URI's last send is kept")

	p.publish(m.uri, map[sourceKey]contribution{m: found(m.uri, "e")}, nil)
	p.closed(m.uri, nil)
	p.publish(m.uri, map[sourceKey]contribution{m: found(m.uri, "e")}, nil)
	require.Len(t, *out, 5)
}

func TestPublisher_IdenticalDiagnosticsAreSentOnce(t *testing.T) {
	t.Parallel()
	p, out := recordingPublisher()
	m := sourceKey{uri: "file:///m.yammm"}
	p.publish(m.uri, map[sourceKey]contribution{m: found(m.uri, "e")}, nil)
	p.publish(m.uri, map[sourceKey]contribution{m: found(m.uri, "e")}, nil)
	assert.Len(t, *out, 1)
	p.publish(m.uri, map[sourceKey]contribution{m: found(m.uri, "f")}, nil)
	assert.Len(t, *out, 2)
}

// A publication carries the version of an open document, and none for a file that is not open.
func TestPublisher_AnOpenDocumentsVersionIsSent(t *testing.T) {
	t.Parallel()
	p, out := recordingPublisher()
	m, lib := sourceKey{uri: "file:///m.yammm"}, sourceKey{uri: "file:///lib.yammm"}
	p.publish(m.uri, map[sourceKey]contribution{m: found(m.uri, "e"), lib: found(lib.uri, "f")}, map[string]int{m.uri: 7})
	require.NotNil(t, lastSent(t, *out, m.uri).version)
	assert.Equal(t, protocol.Integer(7), *lastSent(t, *out, m.uri).version)
	assert.Nil(t, lastSent(t, *out, lib.uri).version)
}

func TestPublisher_NilNotifySendsNothing(t *testing.T) {
	t.Parallel()
	p := newPublisher()
	m := sourceKey{uri: "file:///m.yammm"}
	p.publish(m.uri, map[sourceKey]contribution{m: found(m.uri, "e")}, nil)
	assert.Empty(t, p.sent, "a dropped send is not recorded as sent")
}

// Findings in one document that read different versions of it carry no version, and carry the version again
// once every finding read it.
func TestPublisher_FindingsOfDifferentVersionsCarryNone(t *testing.T) {
	t.Parallel()
	p, out := recordingPublisher()
	d := sourceKey{uri: "file:///d.yammm"}
	p.publish(d.uri, map[sourceKey]contribution{d: found(d.uri, "own")}, map[string]int{d.uri: 1})
	p.publish("file:///m.yammm", map[sourceKey]contribution{d: found(d.uri, "from m")}, map[string]int{d.uri: 2})
	assert.Nil(t, lastSent(t, *out, d.uri).version)

	p.publish(d.uri, map[sourceKey]contribution{d: found(d.uri, "own again")}, map[string]int{d.uri: 2})
	require.NotNil(t, lastSent(t, *out, d.uri).version)
	assert.Equal(t, protocol.Integer(2), *lastSent(t, *out, d.uri).version)
}

// What another entry found in a document that closes read the closed text, so it carries no version when the
// document opens again under the same one; a document not open is sent no version.
func TestPublisher_AClosedDocumentsFindingsCarryNoVersion(t *testing.T) {
	t.Parallel()
	p, out := recordingPublisher()
	d := sourceKey{uri: "file:///d.yammm"}
	open := map[string]int{d.uri: 1}
	p.publish(d.uri, map[sourceKey]contribution{d: found(d.uri, "own")}, open)
	p.publish("file:///m.yammm", map[sourceKey]contribution{d: found(d.uri, "from m")}, open)
	require.NotNil(t, lastSent(t, *out, d.uri).version)

	p.closed(d.uri, nil)
	assert.Nil(t, lastSent(t, *out, d.uri).version, "a document not open was sent a version")
	p.publish(d.uri, map[sourceKey]contribution{d: found(d.uri, "own again")}, open)
	assert.Nil(t, lastSent(t, *out, d.uri).version, "the closed text's findings were labelled with the reopened version")
}
