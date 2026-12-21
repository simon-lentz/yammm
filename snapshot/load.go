package snapshot

import (
	"context"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/diagnosticbuild"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snapread"
	"github.com/simon-lentz/yammm/schema"
)

func init() {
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

// Unmarshal reads a .ys document into a Snapshot of s, whose structural hash must match the document's. It
// refuses a document that breaks the format or the graph's structural facts, and trusts the writer for values
// and invariants unless [WithRevalidation] is given. It takes [WithIssueLimit], [WithRevalidation],
// [WithIntegrityCheck] and [WithWarnings], and panics if s is zero.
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

// unmarshal is [Unmarshal] after its argument and option checks. It stores an accepted document's header in
// header when that is non-nil.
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

// readDocument runs every check [Unmarshal] and [Verify] run, and returns the decoded body only when the
// document is clean.
func (sd *streamDecoder) readDocument(ctx context.Context) ([]instanceGroupWire, diagWire, bool) {
	if err := checkDocument(sd.data); err != nil {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, diagWire{}, false
	}

	if err := sd.decodeHeader(); err != nil {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, diagWire{}, false
	}
	if sd.collector.HasErrors() {
		return nil, diagWire{}, false
	}
	return sd.runPipeline(ctx)
}

// cancelled returns the failure of a call whose ctx is done at its entry.
func cancelled(err error) error {
	return failure(diagnosticbuild.Cancelled(err, err.Error()).Build())
}

func failure(issue diagnostic.Issue) error {
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(issue)
	return c.Err()
}
