package snapshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/jsonstring"
	"github.com/simon-lentz/yammm/schema"
)

// Field order in the wire structs is the format: append a field with omitempty, or bump the version. A writer
// may stop writing a field its reader does not need.

// topLevelKeys is the document's exact key sequence.
var topLevelKeys = [...]string{"yammm_snapshot", "types", "instances", "diagnostics"}

// checkTopLevelKeys holds data to the document's outermost shape: the four top-level keys in order, each once
// and none null, with nothing after the object.
func checkTopLevelKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("expected JSON object: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("expected JSON object, got %s", diag.CutValue(fmt.Sprint(tok)))
	}

	seen := 0
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("expected top-level key: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return fmt.Errorf("expected a top-level key, got %s", diag.CutValue(fmt.Sprint(tok)))
		}
		if seen == len(topLevelKeys) {
			return fmt.Errorf("document carries a fifth top-level key %s; the format has exactly %d",
				diag.QuoteValue(key), len(topLevelKeys))
		}
		if key != topLevelKeys[seen] {
			return fmt.Errorf("top-level key %d is %s, expected %q", seen, diag.QuoteValue(key), topLevelKeys[seen])
		}
		if err := skipValue(dec, key); err != nil {
			return err
		}
		seen++
	}
	if seen != len(topLevelKeys) {
		return fmt.Errorf("document carries %d top-level keys, expected %d; %q is missing",
			seen, len(topLevelKeys), topLevelKeys[seen])
	}

	// More reports false at end of input too, so this read tells a truncated document from a complete one.
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("document ends before the top-level object closes: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("document carries trailing data after the top-level object")
	}
	return nil
}

// skipValue advances past one top-level value and refuses a null. The copy costs less than a walk over the
// tokens.
func skipValue(dec *json.Decoder, key string) error {
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("failed to read the value of %q: %w", key, err)
	}
	if string(raw) == "null" {
		return fmt.Errorf("top-level key %q is null", key)
	}
	return nil
}

// Derived from currentVersion, so a version bump cannot widen the accept range.
const minReadableVersion = currentVersion

const (
	// Version 4 keys the types table by schema name, and version 3 by source path.
	currentVersion = 4

	currentHashAlgoVersion = schema.StructuralHashVersion
)

// headerWire decodes a .ys header. The reader reads past a member it does not declare, such as an earlier
// writer's schema_source.
type headerWire struct {
	Version             int      `json:"version"`
	SchemaName          string   `json:"schema_name"`
	SchemaHash          string   `json:"schema_hash"`
	SchemaHashAlgorithm int      `json:"schema_hash_algorithm"`
	IntegrityHash       string   `json:"integrity_hash"`
	Features            []string `json:"features"`
	// CreatedAt is the member's JSON text, so a header rewrite keeps its bytes.
	CreatedAt   json.RawMessage   `json:"created_at,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	Attestation *attestationWire  `json:"attestation,omitempty"`
}

// marshalHeaderWire holds the header members [buildHeaderBytes] writes beside the version and the hash
// algorithm.
type marshalHeaderWire struct {
	SchemaName    string            `json:"schema_name"`
	SchemaHash    string            `json:"schema_hash"`
	IntegrityHash string            `json:"integrity_hash"`
	Features      []string          `json:"features"`
	CreatedAt     json.RawMessage   `json:"created_at,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	Attestation   *attestationWire  `json:"attestation,omitempty"`
}

// attestationWire is the header's validity claim, absent when the snapshot holds none.
type attestationWire struct {
	Values       bool `json:"values"`
	Associations bool `json:"associations"`
}

type provenanceWire struct {
	SourceName string `json:"source_name"`
	Path       string `json:"path"`
}

// typeTableEntry is one row of the types table. Every other position of the document references a row by
// index.
type typeTableEntry struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
}

// instanceGroupWire is the roots of one table row. Empty Items means the snapshot holds the type with no
// instance.
type instanceGroupWire struct {
	Type  *int       `json:"type"`
	Items []instWire `json:"items"`
}

// instWire is one instance. Type is required for a composed child, and a root that carries one is checked
// against its group.
type instWire struct {
	Key        []any                 `json:"key"`
	Type       *int                  `json:"type,omitempty"`
	Properties map[string]any        `json:"properties"`
	Edges      map[string][]edgeWire `json:"edges,omitempty"`
	Composed   map[string][]instWire `json:"composed,omitempty"`
	Provenance *provenanceWire       `json:"provenance"`
}

// edgeWire is one edge. TargetType is a pointer, so a null or absent reference is malformed and never binds
// to row 0.
type edgeWire struct {
	TargetType *int           `json:"target_type"`
	TargetKey  []any          `json:"target_key"`
	Properties map[string]any `json:"properties"`
}

// statesNothing reports whether the element is null or holds no field with a value.
func (e edgeWire) statesNothing() bool {
	return e.TargetType == nil && len(e.TargetKey) == 0 && len(e.Properties) == 0
}

// conflictWire is the address of the root a duplicate collided with.
type conflictWire struct {
	Type *int  `json:"type"`
	Key  []any `json:"key"`
}

// dupWire is one duplicate record. The reader decodes the three parent members, which Marshal never writes,
// to refuse a record that states one.
type dupWire struct {
	Type       *int          `json:"type"`
	Key        []any         `json:"key"`
	Instance   instWire      `json:"instance"`
	Conflict   *conflictWire `json:"conflict"`
	ParentType *int          `json:"parent_type,omitempty"`
	ParentKey  []any         `json:"parent_key,omitempty"`
	Relation   string        `json:"relation,omitempty"`
}

// statesNothing reports whether the element is null or holds no field with a value, which is one break
// however many facts it leaves unstated. A conflict or provenance object is a value even when empty.
func (d dupWire) statesNothing() bool {
	i := d.Instance
	return d.Type == nil && len(d.Key) == 0 && d.Conflict == nil && d.ParentType == nil && len(d.ParentKey) == 0 && d.Relation == "" &&
		len(i.Key) == 0 && i.Type == nil && len(i.Properties) == 0 && len(i.Edges) == 0 && len(i.Composed) == 0 && i.Provenance == nil
}

type unresolvedWire struct {
	SourceType *int           `json:"source_type"`
	SourceKey  []any          `json:"source_key"`
	Relation   string         `json:"relation"`
	TargetType *int           `json:"target_type"`
	TargetKey  []any          `json:"target_key"`
	Required   bool           `json:"required"`
	Reason     string         `json:"reason"`
	Properties map[string]any `json:"properties,omitempty"`
}

// statesNothing reports whether the element is null or holds no field with a value. A required of false is no
// value, since the wire does not tell it from an absent one.
func (u unresolvedWire) statesNothing() bool {
	return u.SourceType == nil && len(u.SourceKey) == 0 && u.Relation == "" && u.TargetType == nil && len(u.TargetKey) == 0 &&
		!u.Required && u.Reason == "" && len(u.Properties) == 0
}

type diagWire struct {
	Duplicates []dupWire        `json:"duplicates"`
	Unresolved []unresolvedWire `json:"unresolved"`
}

// checkDocument holds data to the document's outermost shape, its member names and its text. Every surface
// that holds the whole document runs it before it decodes the header.
func checkDocument(data []byte) error {
	if err := checkTopLevelKeys(data); err != nil {
		return err
	}
	return checkStrings(data)
}

// readString returns the index of the quote that closes the string at data[i], and whether the string holds
// an escape. It refuses a string encoding/json would rewrite with U+FFFD, and data must be valid JSON.
func readString(data []byte, i int) (int, bool, error) {
	end, escaped := i+1, false
	for data[end] != '"' {
		if data[end] == '\\' {
			end++
			escaped = true
		}
		end++
	}
	body := data[i+1 : end]
	if !utf8.Valid(body) {
		return 0, false, fmt.Errorf("the string at byte %d is not valid UTF-8; encoding/json would read each invalid byte as U+FFFD", i)
	}
	if escaped {
		if at := jsonstring.LoneSurrogate(body); at >= 0 {
			return 0, false, fmt.Errorf("the string at byte %d holds the surrogate escape %s, which is half of no pair; encoding/json would read it as U+FFFD", i, body[at:at+6])
		}
	}
	return end, escaped, nil
}

// checkText refuses the first string of data that [readString] refuses. data is a prefix that ends between
// two values.
func checkText(data []byte) error {
	for i := 0; i < len(data); i++ {
		if data[i] != '"' {
			continue
		}
		end, _, err := readString(data, i)
		if err != nil {
			return err
		}
		i = end
	}
	return nil
}

// invalidMetadata refuses the first key, in order, that is not valid UTF-8 or whose value is not, since
// encoding/json would write each such byte as U+FFFD.
func invalidMetadata(m map[string]string) error {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		switch {
		case !utf8.ValidString(k):
			return fmt.Errorf("metadata key %s is not valid UTF-8", diag.QuoteValue(k))
		case !utf8.ValidString(m[k]):
			return fmt.Errorf("metadata value of %s is not valid UTF-8", diag.QuoteValue(k))
		}
	}
	return nil
}

// wireShape is how the reader decodes one JSON value. A nil shape decodes into any, whose objects are maps.
type wireShape struct {
	isStruct bool
	names    []string              // a struct's JSON names, in field order
	members  map[string]*wireShape // a struct's, by JSON name
	elem     *wireShape            // a map's or a slice's
}

// documentShape is derived from the wire structs, so it cannot drift from them.
var documentShape = func() *wireShape {
	memo := make(map[reflect.Type]*wireShape)
	doc := &wireShape{isStruct: true, members: make(map[string]*wireShape)}
	for _, section := range []struct {
		name string
		typ  reflect.Type
	}{
		{"yammm_snapshot", reflect.TypeFor[headerWire]()},
		{"types", reflect.TypeFor[[]typeTableEntry]()},
		{"instances", reflect.TypeFor[[]instanceGroupWire]()},
		{"diagnostics", reflect.TypeFor[diagWire]()},
	} {
		doc.names = append(doc.names, section.name)
		doc.members[section.name] = shapeOf(section.typ, memo)
	}
	return doc
}()

// shapeOf memoizes t's shape, so a struct that holds itself terminates.
func shapeOf(t reflect.Type, memo map[reflect.Type]*wireShape) *wireShape {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if s, ok := memo[t]; ok {
		return s
	}
	switch t.Kind() {
	case reflect.Struct:
		s := &wireShape{isStruct: true, members: make(map[string]*wireShape, t.NumField())}
		memo[t] = s
		for f := range t.Fields() {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			s.names = append(s.names, name)
			s.members[name] = shapeOf(f.Type, memo)
		}
		return s
	case reflect.Map, reflect.Slice:
		s := &wireShape{}
		memo[t] = s
		s.elem = shapeOf(t.Elem(), memo)
		return s
	default:
		return nil
	}
}

// member returns the shape of the value under name in an object of shape s. When s declares no such name and
// one differs only in case, it returns that declared name.
func (s *wireShape) member(name string) (*wireShape, string) {
	switch {
	case s == nil:
		return nil, ""
	case !s.isStruct:
		return s.elem, ""
	}
	if m, ok := s.members[name]; ok {
		return m, ""
	}
	for _, declared := range s.names {
		if strings.EqualFold(declared, name) {
			return nil, declared
		}
	}
	return nil, ""
}

// smallObject is how many member names [checkStrings] compares one by one. A larger object's are sorted and
// compared once.
const smallObject = 16

// checkStrings refuses the first string [readString] refuses, the first object that repeats a member name,
// and the first that spells a declared name in another case. data must be valid JSON.
func checkStrings(data []byte) error {
	type frame struct {
		start int        // index in names of an object's first name; -1 for an array
		shape *wireShape // how the container decodes
		next  *wireShape // how the next value in it decodes
	}
	var (
		stack  []frame
		names  [][]byte
		atName bool
	)
	open := func(object bool) {
		shape := documentShape
		if len(stack) > 0 {
			shape = stack[len(stack)-1].next
		}
		f := frame{start: -1, shape: shape}
		if object {
			f.start = len(names)
		} else if shape != nil {
			f.next = shape.elem
		}
		stack = append(stack, f)
		atName = object
	}
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '{':
			open(true)
		case '[':
			open(false)
		case '}', ']':
			top := stack[len(stack)-1]
			if top.start >= 0 {
				if own := names[top.start:]; len(own) > smallObject {
					// Sorted in place: the stack drops them next.
					slices.SortFunc(own, bytes.Compare)
					for j := 1; j < len(own); j++ {
						if bytes.Equal(own[j-1], own[j]) {
							return repeatedMemberError(own[j])
						}
					}
				}
				names = names[:top.start]
			}
			stack = stack[:len(stack)-1]
			atName = false
		case ',':
			atName = stack[len(stack)-1].start >= 0
		case '"':
			end, escaped, err := readString(data, i)
			if err != nil {
				return err
			}
			if atName {
				name := data[i+1 : end]
				if escaped {
					var decoded string
					if err := json.Unmarshal(data[i:end+1], &decoded); err != nil {
						return fmt.Errorf("member name %s does not decode: %w", diag.CutValue(string(data[i:end+1])), err)
					}
					name = []byte(decoded)
				}
				top := &stack[len(stack)-1]
				if own := names[top.start:]; len(own) < smallObject && slices.ContainsFunc(own, func(n []byte) bool { return bytes.Equal(n, name) }) {
					return repeatedMemberError(name)
				}
				next, declared := top.shape.member(string(name))
				if declared != "" {
					return fmt.Errorf("an object holds the member %s, which encoding/json reads as the member %q; every member is spelled as the format declares it", diag.QuoteValue(string(name)), declared)
				}
				top.next = next
				names = append(names, name)
				atName = false
			}
			i = end
		}
	}
	return nil
}

func repeatedMemberError(name []byte) error {
	return fmt.Errorf("an object repeats the member %s; every member name occurs once in its object", diag.QuoteValue(string(name)))
}
