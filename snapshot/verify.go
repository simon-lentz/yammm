package snapshot

import (
	"context"

	"github.com/simon-lentz/yammm/schema"
)

// Verify returns the error [Unmarshal] would return for data, without building
// a Snapshot. It takes Unmarshal's options, and panics if s is zero or ctx is
// nil.
func Verify(ctx context.Context, data []byte, s schema.Schema, opts ...Option) error {
	if s.IsZero() {
		panic("snapshot.Verify: zero Schema")
	}
	if ctx == nil {
		panic("snapshot.Verify: nil context")
	}
	cfg := newConfig(opts)
	if err := cfg.refuse("Verify", readTakes...); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return cancelled(err)
	}

	sd := newStreamDecoder(data, s, cfg)
	sd.readDocument(ctx)
	return sd.collector.Err()
}
