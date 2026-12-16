package workspace

import (
	"cmp"
	"encoding/json"
	"hash/fnv"
	"maps"
	"slices"
	"sync"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
)

// NotifyFunc sends an LSP notification to the client.
type NotifyFunc func(method string, params any)

// publisher owns what the client is sent: a URI is sent what every entry's accepted analysis found in each
// source published under it. mu is held across each send, so analyses reach the client in the order accepted.
type publisher struct {
	mu     sync.Mutex
	notify NotifyFunc // nil drops every send
	// sources is keyed by identity, so twin documents and a link's spellings share one entry.
	sources map[sourceKey]*published
	sent    map[string]uint64 // a URI's last diagnostics, hashed
}

// sourceKey names a source by its identity, or by its URI when it has none: a markdown document, or a document
// the resolver refused.
type sourceKey struct {
	id  location.SourceID
	uri string
}

type published struct {
	uri     string             // where the diagnostics go out
	sentURI string             // where they last went out
	byEntry map[string]finding // by the URI of the entry that found them
}

// finding is what one entry's analysis found in a source, and the version of the document at the source's URI
// that it read, nil when none was open.
type finding struct {
	diags   []protocol.Diagnostic
	version *protocol.Integer
}

func newPublisher() publisher {
	return publisher{sources: make(map[sourceKey]*published), sent: make(map[string]uint64)}
}

// contribution is what one analysis found in one source.
type contribution struct {
	uri   string
	diags []protocol.Diagnostic
}

func contributions(s *analysis.Snapshot) map[sourceKey]contribution {
	out := make(map[sourceKey]contribution)
	for _, d := range s.LSPDiagnostics {
		key := sourceKey{id: d.Source}
		if d.Source.IsZero() {
			key = sourceKey{uri: d.URI}
		}
		c := out[key]
		c.uri, c.diags = d.URI, append(c.diags, d.Diagnostic)
		out[key] = c
	}
	return out
}

// publish replaces what entry found with found, and sends every URI whose diagnostics that changes. The
// caller holds mu.
func (p *publisher) publish(entry string, found map[sourceKey]contribution, versions map[string]int) {
	touched := p.forget(entry)
	for key, c := range found {
		src := p.sources[key]
		if src == nil {
			src = &published{byEntry: make(map[string]finding)}
			p.sources[key] = src
		}
		src.uri = c.uri
		src.byEntry[entry] = finding{diags: c.diags, version: versionOf(versions, c.uri)}
		touched[key] = struct{}{}
	}
	p.flush(touched, versions)
}

// closed forgets what the entry at uri found, sends what that changes, and forgets what uri was last sent, so
// the document opened again is sent its diagnostics. The caller holds mu.
func (p *publisher) closed(uri string, versions map[string]int) {
	touched := p.forget(uri)
	// What other entries found in the document read the closed text, whose version a reopened one can reuse.
	for key, src := range p.sources {
		if src.uri != uri {
			continue
		}
		for entry, f := range src.byEntry {
			f.version = nil
			src.byEntry[entry] = f
		}
		touched[key] = struct{}{}
	}
	p.flush(touched, versions)
	delete(p.sent, uri)
}

// forget returns the sources entry found something in, and removes what it found.
func (p *publisher) forget(entry string) map[sourceKey]struct{} {
	touched := make(map[sourceKey]struct{})
	for key, src := range p.sources {
		if _, ok := src.byEntry[entry]; ok {
			delete(src.byEntry, entry)
			touched[key] = struct{}{}
		}
	}
	return touched
}

// flush sends each URI a touched source was or is published under, and drops a source no entry still finds
// anything in.
func (p *publisher) flush(touched map[sourceKey]struct{}, versions map[string]int) {
	uris := make(map[string]struct{})
	for key := range touched {
		src := p.sources[key]
		uris[src.uri] = struct{}{}
		if src.sentURI != "" {
			uris[src.sentURI] = struct{}{}
		}
	}
	for uri := range uris {
		diags, version, found := p.diagnosticsFor(uri)
		if !found {
			version = versionOf(versions, uri)
		}
		p.send(uri, diags, version)
	}
	for key := range touched {
		src := p.sources[key]
		src.sentURI = src.uri
		if len(src.byEntry) == 0 {
			delete(p.sources, key)
		}
	}
}

// diagnosticsFor returns the diagnostics of every source published under uri, each once, in the order of the
// entries' URIs. version is the one version of the document every finding read, else nil, and found reports
// whether any source is published under uri.
func (p *publisher) diagnosticsFor(uri string) (out []protocol.Diagnostic, version *protocol.Integer, found bool) {
	out = []protocol.Diagnostic{}
	seen := make(map[string]bool)
	mixed := false
	keys := slices.SortedFunc(maps.Keys(p.sources), func(a, b sourceKey) int {
		return cmp.Or(cmp.Compare(a.id.String(), b.id.String()), cmp.Compare(a.uri, b.uri))
	})
	for _, key := range keys {
		src := p.sources[key]
		if src.uri != uri {
			continue
		}
		for _, entry := range slices.Sorted(maps.Keys(src.byEntry)) {
			f := src.byEntry[entry]
			if !found {
				version, found = f.version, true
			} else if !sameVersion(version, f.version) {
				mixed = true
			}
			for _, d := range f.diags {
				data, err := json.Marshal(d)
				if err == nil && seen[string(data)] {
					continue
				}
				seen[string(data)] = true
				out = append(out, d)
			}
		}
	}
	if mixed {
		version = nil
	}
	return out, version, found
}

func sameVersion(a, b *protocol.Integer) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// versionOf returns the version of the open document at uri, or nil.
func versionOf(versions map[string]int, uri string) *protocol.Integer {
	v, open := versions[uri]
	if !open {
		return nil
	}
	version := protocol.Integer(v) //nolint:gosec // LSP version fits int32
	return &version
}

// send sends uri its diagnostics unless they are those it was last sent.
func (p *publisher) send(uri string, diagnostics []protocol.Diagnostic, version *protocol.Integer) {
	if p.notify == nil {
		return
	}
	if data, err := json.Marshal(diagnostics); err == nil {
		h := fnv.New64a()
		_, _ = h.Write(data)
		hash := h.Sum64()
		if prev, ok := p.sent[uri]; ok && prev == hash {
			return
		}
		p.sent[uri] = hash
	}
	p.notify(protocol.ServerTextDocumentPublishDiagnostics,
		protocol.PublishDiagnosticsParams{URI: uri, Diagnostics: diagnostics, Version: version})
}
