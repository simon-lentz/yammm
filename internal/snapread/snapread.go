// Package snapread lets the module's CLI read a .ys document and its header in one decode. snapshot.ReadHeader
// refuses a header past snapshot.MaxHeaderSize, which snapshot.Unmarshal accepts. The snapshot package sets
// the function when it is initialized.
package snapread

import (
	"context"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/schema"
)

// UnmarshalWithHeader is snapshot.Unmarshal with no options that also returns the header the decode accepted,
// a *snapshot.Header. Beside an error it returns the zero Snapshot and a nil header. The header is typed any
// because snapshot imports this package.
var UnmarshalWithHeader func(ctx context.Context, data []byte, s schema.Schema) (graph.Snapshot, any, error)
