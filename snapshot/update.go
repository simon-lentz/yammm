package snapshot

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
)

// UpdateMetadata returns data with its header's metadata as edit leaves it and its integrity hash recomputed,
// and keeps every byte outside the header. edit changes meta, which is never nil, in place, and an error from
// it ends the call and is returned as it is. UpdateMetadata updates every document [Unmarshal] accepts under
// its default options, and returns a *[diagnostic.ResultError] for a document it refuses or metadata that is
// not valid UTF-8. It takes [WithIntegrityCheck] alone, and panics if ctx or edit is nil.
func UpdateMetadata(
	ctx context.Context,
	data []byte,
	edit func(meta map[string]string) error,
	opts ...Option,
) ([]byte, error) {
	if ctx == nil {
		panic("snapshot.UpdateMetadata: nil context")
	}
	if edit == nil {
		panic("snapshot.UpdateMetadata: nil edit")
	}
	cfg := newConfig(opts)
	if err := cfg.refuse("UpdateMetadata", optIntegrityCheck); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, cancelled(err)
	}

	if err := checkDocument(data); err != nil {
		return nil, malformed(err)
	}

	sd := newStreamDecoder(data, schema.Schema{}, cfg)
	if err := sd.decodeHeader(); err != nil {
		return nil, malformed(err)
	}
	// decodeHeader reports a refused version, feature or hash algorithm on the collector and returns nil.
	if sd.collector.HasErrors() {
		return nil, sd.collector.Err()
	}
	if !cfg.skipIntegrityCheck && sd.verifyIntegrity() != IntegrityOK {
		return nil, sd.collector.Err()
	}

	meta := sd.header.Metadata
	if meta == nil {
		meta = make(map[string]string)
	}
	if err := edit(meta); err != nil {
		return nil, err
	}
	if err := invalidMetadata(meta); err != nil {
		return nil, malformed(err)
	}

	prefix, suffix := data[:sd.headerOffset], data[sd.bodyOffset:]
	indent := headerIndent(data)
	members, err := updatedMembers(data[sd.headerOffset:sd.bodyOffset], meta, indent)
	if err != nil {
		return nil, malformed(err)
	}
	header := func(integrityHash string) []byte {
		hash := newHeaderMember("integrity_hash", []byte(`"`+integrityHash+`"`))
		return writeHeader(append(slices.Clip(members), hash), indent)
	}
	updated := header(sha256Sum(prefix, header(""), suffix))
	return slices.Concat(prefix, updated, suffix), nil
}

func malformed(err error) error {
	return failure(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED, err.Error()).Build())
}

// headerMember is one member of a header. key and value are the JSON text of its name and its value.
type headerMember struct {
	name       string
	key, value []byte
}

func newHeaderMember(name string, value []byte) headerMember {
	return headerMember{name: name, key: []byte(`"` + name + `"`), value: value}
}

// updatedMembers returns header's members as written, save its metadata, which meta replaces, and its
// integrity_hash, which the caller adds. An empty meta writes no member.
func updatedMembers(header []byte, meta map[string]string, indent string) ([]headerMember, error) {
	dec := json.NewDecoder(bytes.NewReader(header))
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("read the header: %w", err)
	}
	var members []headerMember
	for dec.More() {
		start := dec.InputOffset()
		start += int64(bytes.IndexByte(header[start:], '"'))
		tok, err := dec.Token()
		name, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("read a header member's name: got %v, %w", tok, err)
		}
		m := headerMember{name: name, key: header[start:dec.InputOffset()]}
		if err := dec.Decode((*json.RawMessage)(&m.value)); err != nil {
			return nil, fmt.Errorf("read the header member %s: %w", diagnostic.QuoteValue(m.name), err)
		}
		if m.name != "metadata" && m.name != "integrity_hash" {
			members = append(members, m)
		}
	}
	if len(meta) > 0 {
		value, err := marshalValue(meta, indent, 2)
		if err != nil {
			return nil, err
		}
		members = append(members, newHeaderMember("metadata", value))
	}
	return members, nil
}

// writeHeader returns members as the object [Marshal] writes under indent: the members the format declares in
// its order, then the others in the order given.
func writeHeader(members []headerMember, indent string) []byte {
	declared := documentShape.members["yammm_snapshot"].names
	rank := func(m headerMember) int {
		if i := slices.Index(declared, m.name); i >= 0 {
			return i
		}
		return len(declared)
	}
	slices.SortStableFunc(members, func(a, b headerMember) int { return cmp.Compare(rank(a), rank(b)) })

	colon, lead, tail := ":", "", ""
	if indent != "" {
		colon, lead, tail = ": ", "\n"+indent+indent, "\n"+indent
	}
	var b bytes.Buffer
	separator := "{"
	for _, m := range members {
		b.WriteString(separator + lead)
		b.Write(m.key)
		b.WriteString(colon)
		b.Write(m.value)
		separator = ","
	}
	b.WriteString(tail + "}")
	return b.Bytes()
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
