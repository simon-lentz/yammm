package snapshot

import (
	"bytes"
	"context"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snapread"
	"github.com/simon-lentz/yammm/schema"
)

func init() {
	snapread.HeaderOf = func(ctx context.Context, data []byte) (any, error) {
		if ctx == nil {
			panic("snapread.HeaderOf: nil context")
		}
		h, err := readHeader(ctx, bytes.NewReader(data), int64(len(data))+1)
		if err != nil {
			return nil, err
		}
		return h, nil
	}
	snapread.UnmarshalWithHeader = func(ctx context.Context, data []byte, s schema.Schema) (graph.Snapshot, any, error) {
		checkUnmarshalArgs(ctx, s)
		var h Header
		snap, err := unmarshal(ctx, data, s, newConfig(nil), &h)
		if err != nil {
			return graph.Snapshot{}, nil, err
		}
		return snap, &h, nil
	}
}

// readTakes is the options [Unmarshal] and [Verify] take.
var readTakes = []optionKind{optIssueLimit, optRevalidation, optIntegrityCheck, optWarnings}

// Unmarshal reads a .ys document into a Snapshot of s, whose structural hash must
// match the document's. It refuses a document that breaks the format or the
// graph's structural facts, and trusts the writer for values and invariants
// unless [WithRevalidation] is given. It panics if s is zero or ctx is nil.
func Unmarshal(ctx context.Context, data []byte, s schema.Schema, opts ...Option) (graph.Snapshot, error) {
	checkUnmarshalArgs(ctx, s)
	cfg := newConfig(opts)
	if err := cfg.refuse("Unmarshal", readTakes...); err != nil {
		return graph.Snapshot{}, err
	}
	return unmarshal(ctx, data, s, cfg, nil)
}

func checkUnmarshalArgs(ctx context.Context, s schema.Schema) {
	if s.IsZero() {
		panic("snapshot.Unmarshal: zero Schema")
	}
	if ctx == nil {
		panic("snapshot.Unmarshal: nil context")
	}
}

// unmarshal is [Unmarshal] after its argument and option checks. When header
// is non-nil and the document is accepted, it stores the decoded header there,
// which the snapshot does not carry.
func unmarshal(ctx context.Context, data []byte, s schema.Schema, cfg config, header *Header) (graph.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return graph.Snapshot{}, cancelled(err)
	}

	sd := newStreamDecoder(data, s, cfg)
	groups, diags, ok := sd.readDocument(ctx)
	if !ok {
		return graph.Snapshot{}, sd.collector.Err()
	}

	if header != nil {
		*header = sd.decodedHeader()
	}
	return snapparts.Rebuild[graph.Snapshot](s, sd.loadDocument(groups, diags)), nil
}

// readDocument runs every check [Unmarshal] and [Verify] run on a document, the
// document's text and shape, its header and types table, then its body, and
// returns the decoded body only when the document is clean.
func (sd *streamDecoder) readDocument(ctx context.Context) ([]instanceGroupWire, diagWire, bool) {
	if err := checkDocument(sd.data); err != nil {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, diagWire{}, false
	}

	// Steps 1-3: Decode and validate header, types, schema hash.
	if err := sd.decodeHeader(); err != nil {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, diagWire{}, false
	}
	if sd.collector.HasErrors() {
		return nil, diagWire{}, false
	}
	return sd.runPipeline(ctx)
}

// cancelled returns the failure of a call whose ctx is done at its entry.
func cancelled(err error) error {
	return failure(diagbuild.Cancelled(err, err.Error()).Build())
}

// failure returns the error that holds issue alone.
func failure(issue diag.Issue) error {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(issue)
	return c.Err()
}
