package snapshot

import (
	"bytes"
	"context"
	"fmt"
	"maps"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// UpdateMetadata returns data with its header's metadata replaced by newMeta and its integrity hash
// recomputed, and keeps every byte outside the header. It updates every document [Unmarshal] accepts under
// its default options. It takes [WithIntegrityCheck] alone, and refuses a hash that does not verify and
// metadata that is not valid UTF-8. It returns nil and a *[diag.ResultError] for a document it refuses, and
// panics if ctx is nil.
func UpdateMetadata(
	ctx context.Context,
	data []byte,
	newMeta map[string]string,
	opts ...Option,
) ([]byte, error) {
	if ctx == nil {
		panic("snapshot.UpdateMetadata: nil context")
	}
	cfg := newConfig(opts)
	if err := cfg.refuse("UpdateMetadata", optIntegrityCheck); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, cancelled(err)
	}

	if err := checkDocument(data); err != nil {
		return nil, failure(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("snapshot.UpdateMetadata: %v", err)).Build())
	}

	sd := newStreamDecoder(data, schema.Schema{}, cfg)
	if err := sd.decodeHeader(); err != nil {
		return nil, failure(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("snapshot.UpdateMetadata: header parse failed: %v", err)).Build())
	}
	// decodeHeader reports a refused version, feature or hash algorithm on the collector and returns nil.
	if sd.collector.HasErrors() {
		return nil, sd.collector.Err()
	}
	if !cfg.skipIntegrityCheck && sd.verifyIntegrity() != IntegrityOK {
		return nil, sd.collector.Err()
	}

	// Judged once the document is, so a fault of the document is reported first.
	if err := invalidMetadata(newMeta); err != nil {
		return nil, failure(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("snapshot.UpdateMetadata: %v", err)).Build())
	}

	var meta map[string]string
	if len(newMeta) > 0 {
		meta = maps.Clone(newMeta)
	}
	hdr := marshalHeaderWire{
		SchemaName: sd.header.SchemaName,
		SchemaHash: sd.header.SchemaHash,
		Features:   sd.header.Features,
		Metadata:   meta,
		// Kept nil when the input states no claim: nothing here read the body.
		Attestation: sd.header.Attestation,
	}
	if string(sd.header.CreatedAt) != "null" {
		hdr.CreatedAt = sd.header.CreatedAt
	}

	prefix, suffix := data[:sd.headerOffset], data[sd.bodyOffset:]
	indent := headerIndent(data)
	version, hashAlgo := sd.header.Version, sd.header.SchemaHashAlgorithm
	hdr.IntegrityHash = sha256Sum(prefix, buildHeaderBytes(hdr, indent, version, hashAlgo), suffix)
	header := buildHeaderBytes(hdr, indent, version, hashAlgo)

	out := make([]byte, 0, len(prefix)+len(header)+len(suffix))
	out = append(out, prefix...)
	out = append(out, header...)
	out = append(out, suffix...)
	return out, nil
}

// headerIndent returns the indent [Marshal] wrote data with, or "" when no line feed follows the opening
// brace. An indent can hold a line feed, so the first one after the brace ends the prefix.
func headerIndent(data []byte) string {
	brace := bytes.IndexByte(data, '{')
	name := brace + 1 + bytes.IndexByte(data[brace+1:], '"')
	if name > brace+1 && data[brace+1] == '\n' {
		return string(data[brace+2 : name])
	}
	return ""
}
