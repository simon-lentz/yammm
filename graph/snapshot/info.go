package snapshot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/schema"
)

// TypeRef is a type identity as a .ys document states it: the declaring schema's name and the type's name. A
// schema name is unique in an import closure, so two types of one name stay apart.
type TypeRef struct {
	Schema string
	Name   string
}

// String returns the identity as "schema#name".
func (r TypeRef) String() string {
	return r.Schema + "#" + r.Name
}

// MarshalText returns the [TypeRef.String] form, so a map keyed by TypeRef marshals as JSON. Its error is
// always nil.
func (r TypeRef) MarshalText() ([]byte, error) {
	return []byte(r.String()), nil
}

// Header is what a .ys document's header and types table state.
type Header struct {
	Version             int
	SchemaName          string
	SchemaHash          string
	SchemaHashAlgorithm int
	IntegrityHash       string            // as stored, not a verification result
	CreatedAt           time.Time         // zero when the header states none
	Metadata            map[string]string // user annotations, nil if absent

	// Types holds one entry per types-table row.
	Types []TypeRef

	// Attestation is the header's validity claim, or nil for a document that states none.
	Attestation *graph.Attestation
}

// Info is a .ys document's header and a summary of its body, as [Stat] reads them. InstanceCounts holds the
// number of roots of each type an instances group names.
type Info struct {
	Header

	InstanceCounts  map[TypeRef]int
	TotalInstances  int
	TotalEdges      int
	DuplicateCount  int
	UnresolvedCount int

	IntegrityStatus IntegrityStatus
}

// IntegrityStatus is the result of [Stat]'s integrity-hash check. The zero value names no status.
type IntegrityStatus uint8

const (
	// IntegrityOK: the stored hash matches the document's content.
	IntegrityOK IntegrityStatus = iota + 1
	// IntegrityMismatch: the stored hash does not match the content, or the header holds no hash.
	IntegrityMismatch
)

// String returns "ok" or "mismatch", and IntegrityStatus(n) for any other value.
func (s IntegrityStatus) String() string {
	switch s {
	case IntegrityOK:
		return "ok"
	case IntegrityMismatch:
		return "mismatch"
	default:
		return fmt.Sprintf("IntegrityStatus(%d)", uint8(s))
	}
}

// Stat reads a .ys document's header and summarizes its body without a schema. It can accept a document that
// [Unmarshal] refuses, and its error, a *[diagnostic.ResultError], holds at most 100 failures. It returns a
// nil Info for a document it cannot decode, one whose header or types table breaks a rule, and a cancelled
// context, and an Info beside the error for any other break, so read the error first. It panics if ctx is
// nil.
func Stat(ctx context.Context, data []byte) (*Info, error) {
	if ctx == nil {
		panic("snapshot.Stat: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, cancelled(err)
	}

	sd := newStreamDecoder(data, schema.Schema{}, newConfig(nil))
	if err := checkDocument(data); err != nil {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, sd.collector.Err()
	}

	if err := sd.decodeHeader(); err != nil {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, sd.collector.Err()
	}
	if sd.collector.HasErrors() {
		return nil, sd.collector.Err()
	}

	groups, diags, err := sd.decodeSections()
	if err != nil {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, sd.collector.Err()
	}
	integrityStatus, err := sd.validateBody(ctx, groups, diags)
	if err != nil {
		return nil, sd.collector.Err()
	}
	counts, totalEdges := sd.countInstances(groups)

	totalInstances := 0
	for _, c := range counts {
		totalInstances += c
	}

	return &Info{
		Header:          sd.decodedHeader(),
		InstanceCounts:  counts,
		TotalInstances:  totalInstances,
		TotalEdges:      totalEdges,
		DuplicateCount:  len(diags.Duplicates),
		UnresolvedCount: len(diags.Unresolved),
		IntegrityStatus: integrityStatus,
	}, sd.collector.Err()
}

// ReadHeader reads a .ys document's header and types table from r, without decoding the body or verifying the
// integrity hash. It accepts a schema hash algorithm this package does not read, and
// [Header.SchemaHashMatches] compares the header with a loaded schema. It returns nil and a
// *[diagnostic.ResultError] for a header it refuses: a truncated one is E_SNAPSHOT_MALFORMED, and an error
// from r a Fatal E_SNAPSHOT_IO.
func ReadHeader(ctx context.Context, r io.Reader) (*Header, error) {
	if ctx == nil {
		panic("snapshot.ReadHeader: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, cancelled(err)
	}
	return readHeader(r)
}

// readHeader is [ReadHeader] with no context.
func readHeader(r io.Reader) (*Header, error) {
	input := &errorKeeper{r: r}
	cfg := newConfig(nil)
	cfg.headerOnly = true
	// The decoder keeps no bytes it has decoded, so the text rule reads this copy.
	var read bytes.Buffer
	sd := newStreamDecoderFromReader(io.TeeReader(input, &read), schema.Schema{}, cfg)

	if err := sd.decodeHeader(); err != nil {
		if input.err != nil {
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Fatal, E_SNAPSHOT_IO,
				"read header: "+input.err.Error()).
				WithDetail(diagnostic.DetailKeyDetail, input.err.Error()).
				WithCause(input.err).
				Build())
			return nil, sd.collector.Err()
		}
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, sd.collector.Err()
	}
	if sd.collector.HasErrors() {
		return nil, sd.collector.Err()
	}
	if err := checkText(read.Bytes()[:sd.typesEnd]); err != nil {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, sd.collector.Err()
	}

	h := sd.decodedHeader()
	return &h, nil
}

// errorKeeper keeps the first error of r that is no truncation, since the JSON decoder drops one returned
// beside data.
type errorKeeper struct {
	r   io.Reader
	err error
}

func (k *errorKeeper) Read(p []byte) (int, error) {
	n, err := k.r.Read(p)
	if err != nil && k.err == nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		k.err = err
	}
	return n, err //nolint:wrapcheck // io.Reader pass-through: callers depend on unwrapped io.EOF and io.ErrUnexpectedEOF sentinels.
}

func (sd *streamDecoder) decodedHeader() Header {
	return Header{
		Version:             sd.header.Version,
		SchemaName:          sd.header.SchemaName,
		SchemaHash:          sd.header.SchemaHash,
		SchemaHashAlgorithm: sd.header.SchemaHashAlgorithm,
		IntegrityHash:       sd.header.IntegrityHash,
		CreatedAt:           sd.createdAt,
		Metadata:            sd.header.Metadata,
		Types:               sd.typeRefs(),
		Attestation:         sd.headerAttestation(),
	}
}

func (sd *streamDecoder) headerAttestation() *graph.Attestation {
	a := sd.header.Attestation
	if a == nil {
		return nil
	}
	return &graph.Attestation{Values: a.Values, Associations: a.Associations}
}

// SchemaHashMatches reports whether the header's SchemaHash equals [schema.StructuralHash] of s, which hashes
// s's import closure on each call. It returns false for a nil receiver, a zero s, an empty SchemaHash, or a
// SchemaHashAlgorithm other than [schema.StructuralHashVersion].
func (h *Header) SchemaHashMatches(s schema.Schema) bool {
	if h == nil || s.IsZero() || h.SchemaHash == "" {
		return false
	}
	if h.SchemaHashAlgorithm != schema.StructuralHashVersion {
		return false
	}
	hash := schema.StructuralHash(s)
	if hash == "" {
		return false
	}
	return h.SchemaHash == hash
}
