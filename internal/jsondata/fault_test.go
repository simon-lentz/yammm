package jsondata_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/jsonc"

	"github.com/simon-lentz/yammm/internal/jsondata"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

// Most documents put that byte away from the start of the read that failed. The parse stops at the fault and
// reports it once.
func TestParse_PlacesAFaultAtTheOffendingByte(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		doc          string
		msg          string
		byteOffset   int
		line, column int
	}{
		// An element the decoder reads whole.
		{"a bare word inside an element", `{"A": [{oops}]}`, "error reading array element", 8, 1, 9},
		{"a missing comma between members", `{"A": [{"x": 1 "y": 2}]}`, "error reading array element", 15, 1, 16},
		{"a missing comma on a later line", "{\"A\": [\n{\n  \"a\": 1\n  \"b\": 2\n}]}", "error reading array element", 21, 4, 3},
		{"a doubled comma between elements", `{"A": [{},,{}]}`, "error reading array element", 10, 1, 11},
		// jsonc blanks a comma a closer follows, so "[," can still close.
		{"a comma before the first element", `{"A": [,{}]}`, "error reading array element", 8, 1, 9},
		{"a doubled comma across lines", "{\"A\": [{}, {}  ,\n  , {}]}", "error reading array element", 19, 2, 3},
		{"a control character inside a string", "{\"A\": [{\"s\": \"a\x01b\"}]}", "error reading array element", 15, 1, 16},
		{"a literal cut short", `{"A": [{"n": tru}]}`, "error reading array element", 16, 1, 17},
		{"a fault after invalid UTF-8", "{\"A\": [{\"k\": \"\xff\"}, {\"x\" 1}]}", "error reading array element", 24, 1, 25},
		{"a line break inside a string", "{\"A\": [\n  {\"k\": 1,\n   \"s\": \"x\n\"}]}", "error reading array element", 29, 3, 11},
		{"a document that ends inside a comment", `{"A": [1, /* c`, "error reading array element", 14, 1, 15},
		{"a document that ends inside a comment after a line feed", "{\"A\": [1, /* c\n d", "error reading array element", 17, 2, 3},
		{"a document that ends inside a comment after a carriage return", "{\"A\": [1, /* c\r d", "error reading array element", 17, 2, 3},
		{"a document that ends inside a comment holding a tab", "{\"A\": [1, /* a\tb", "error reading array element", 16, 1, 17},
		// jsonc gives "/*" at the very end back unchanged, so the decoder reads a slash.
		{"a document that ends in a comment opener", `{"A": [1, /*`, "error reading array element", 12, 1, 13},
		{"a document that ends in a slash", `{"A": [1, /`, "error reading array element", 11, 1, 12},
		{"a slash that starts no comment", `{"A": [1, /x]}`, "error reading array element", 11, 1, 12},
		{"a comment inside a literal", `{"A": [tr/**/ue]}`, "error reading array element", 9, 1, 10},
		{"a doubled comma before a closing bracket", `{"A": [{},,]}`, "error reading array element", 10, 1, 11},
		{"a doubled comma before a closing brace", `{"A": [{"x": 1,,}]}`, "error reading array element", 15, 1, 16},
		{"a document that ends inside an element", `{"Person": [{"name":`, "error reading array element", 20, 1, 21},
		{"a digit after a leading zero", `{"A": [0x]}`, "error reading array element", 8, 1, 9},
		{"a fault after a negative exponent", `{"A": [1e-5x]}`, "error reading array element", 11, 1, 12},
		{"a fault after an upper-case exponent", `{"A": [1E5x]}`, "error reading array element", 10, 1, 11},
		{"a document that ends inside a literal", `{"A": [tru`, "error reading array element", 10, 1, 11},
		{"a fault after false", `{"A": [false x]}`, "error reading array element", 13, 1, 14},
		{"the last control character inside a string", "{\"A\": [\"\x1f\"]}", "error reading array element", 8, 1, 9},
		{"a fault after a solidus escape", `{"A": ["\/", x]}`, "error reading array element", 13, 1, 14},
		{"a fault after a backspace escape", `{"A": ["\b", x]}`, "error reading array element", 13, 1, 14},
		{"a fault after an upper-case hex escape", `{"A": ["\u00FF", x]}`, "error reading array element", 17, 1, 18},
		{"a fault after a carriage return", "{\"A\": [\r1x]}", "error reading array element", 9, 2, 2},
		{"a fault after a tab", "{\"A\": [\t1x]}", "error reading array element", 9, 1, 10},
		{"a fault after a line comment a carriage return ends", "{\"A\": [1, // c\rx]}", "error reading array element", 15, 2, 1},

		// The root value.
		{"a bare word at the root", `  x`, "invalid JSON", 2, 1, 3},
		{"a word with a fault at the root", `trux`, "invalid JSON", 3, 1, 4},
		{"a bare word after a comment", "// header\nx", "invalid JSON", 10, 2, 1},
		{"a bare word after a comment a carriage return ends", "// header\rx", "invalid JSON", 10, 2, 1},
		{"a second byte order mark", "\uFEFF\uFEFF{}", "invalid JSON", 3, 1, 2},
		{"an array root after blank lines", "\n\n  [1]", "expected object at root", 4, 3, 3},
		{"an array root after a comment", "// header\n[1]", "expected object at root", 10, 2, 1},
		{"an array root after white space", "  [\n]\n", "expected object at root", 2, 1, 3},

		// A key of the root object.
		{"a missing comma after an array", `{"A": [{"x": 1}] "B": []}`, "error reading key", 17, 1, 18},
		{"a comma before the first key", `{,"A": []}`, "error reading key", 2, 1, 3},
		{"a doubled comma in the root", `{"A": [],,}`, "error reading key", 9, 1, 10},
		{"a literal where a name belongs", `{null: []}`, "error reading key", 1, 1, 2},
		{"a word cut short where a name belongs", `{tru}`, "error reading key", 1, 1, 2},
		{"a number where a name belongs", `{-1: []}`, "error reading key", 1, 1, 2},
		{"a number where a later name belongs", `{"A": [], -"B": []}`, "error reading key", 10, 1, 11},
		{"a slash where a name belongs", `{/"A": []}`, "error reading key", 2, 1, 3},
		{"a document that ends after a comma", `{"A": [],`, "error reading key", 9, 1, 10},

		// The value of a refused type name, which the decoder reads whole.
		{"a fault inside a refused name's value", "{\"a b\": [\n  {},\n  {x}]}", "error skipping value", 19, 3, 4},

		// The value of a type name.
		{"a bare word as a value", `{"A": x, "B": []}`, "error reading array", 6, 1, 7},
		{"a line break inside a string value", "{\"A\": \"abc\nx\"}", "error reading array", 10, 1, 11},
		{"a fault inside a value that is not an array", `{"A": {"x": [}, "B": []}`, "error skipping value", 13, 1, 14},
		{"a word where a name belongs in a value that is not an array", `{"A": {t"x": 1}}`, "error skipping value", 7, 1, 8},
		{"a comma after a name", `{"A",}`, "error reading array", 4, 1, 5},

		// The closing delimiters.
		{"an array closed by a brace", `{"A": [{"x": 1}}, "B": []}`, "error reading closing bracket", 15, 1, 16},
		{"an empty array closed by a brace", `{"A": [}`, "error reading closing bracket", 7, 1, 8},
		{"a root closed by a bracket", `{"A": [{"x": 1}]]`, "error reading closing brace", 16, 1, 17},
		{"an empty root closed by a bracket", `{]`, "error reading closing brace", 1, 1, 2},

		// Positions are measured in the bytes passed in.
		{"a fault after a comment holding a multibyte rune", `{"A": [/* naïve */ {oops}]}`, "error reading array element", 21, 1, 21},
		{"a fault after a byte order mark", "\uFEFF{\"A\": [{oops}]}", "error reading array element", 11, 1, 10},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, result := parseDoc(t, c.doc)
			found := false
			for issue := range result.Issues() {
				start := issue.Span().Start
				if issue.Code() == jsondata.E_DATA_PARSE && issue.Message() == c.msg &&
					start.Offset == c.byteOffset && start.Line == c.line && start.Column == c.column {
					found = true
				}
				if issue.HasSpan() {
					assert.LessOrEqual(t, start.Offset, c.byteOffset, "%q is past the fault", issue.Message())
				}
			}
			require.True(t, found, "no %q at byte %d (%d:%d); got%s", c.msg, c.byteOffset, c.line, c.column, describe(result))
			assert.LessOrEqual(t, len(decoderFaultOffsets(result)), 1, describe(result))
		})
	}
}

func TestParse_AFaultStillNamesWhatTheDecoderSaid(t *testing.T) {
	t.Parallel()
	_, result := parseDoc(t, `{"A": [{oops}]}`)
	assert.Contains(t, detailAt(result, "error reading array element"), "invalid character 'o'")
}

// A continuation can still complete the token, so the fault is the end of the input. Only the placement is
// asked, since the message for such a document differs between implementations of encoding/json.
func TestParse_ATokenTheInputCutsShortFaultsAtTheEnd(t *testing.T) {
	t.Parallel()
	for _, doc := range []string{
		`{"A": [0`, `{"A": [12`, `{"A": [-`, `{"A": [1.`, `{"A": [1e`, `{"A": [1e-`, `{"A": [1E+`,
		`{"A": [tru`, `{"A": [fals`, `{"A": [nul`, `{"A": ["\u00`, `{"A": ["\`, `{"A": [/`, `{"A": [,`,
	} {
		_, result := parseDoc(t, doc)
		assert.Equal(t, []int{len(doc)}, decoderFaultOffsets(result), "%q:%s", doc, describe(result))
	}
}

// The parse runs faultOffset only after a read fails, so each document jsonc accepts is also read with a fault
// after what it accepts.
func TestParse_ReadsWhatJsoncAccepts(t *testing.T) {
	t.Parallel()
	for _, doc := range []string{
		`{"A": [,]}`,
		`{,}`,
		`{"A": [{}, ], }`,
		`{"A": [{"x": 1, /* c */ }] // end` + "\n}",
		"{\"A\": [\n// c, ]\n{}]}",
	} {
		_, result := parseDoc(t, doc)
		assert.Empty(t, decoderFaultOffsets(result), "%q:%s", doc, describe(result))
	}
	for _, value := range []string{
		`[,]`, `{,}`, `[{}, ]`, `{"x": 1,}`, `[1,]`,
		`[{"x": 1, /* c */ }] // end` + "\n",
		"[\n// c, ]\n{}]",
	} {
		doc := `{"A": ` + value + `, "B": @}`
		_, result := parseDoc(t, doc)
		assert.Equal(t, []int{strings.IndexByte(doc, '@')}, decoderFaultOffsets(result), "%q:%s", doc, describe(result))
	}
}

// prefixVerdict is what a fresh decoder makes of a prefix of a document when it performs Parse's reads over
// it.
type prefixVerdict int

const (
	prefixComplete prefixVerdict = iota // every read succeeds
	prefixEnded                         // a read runs out of input
	prefixFailed                        // a read meets a byte no continuation repairs
)

var byteOrderMark = []byte("\uFEFF")

// refusesTypeName reports whether Parse refuses name as a type name.
func refusesTypeName(name string) bool {
	key, err := json.Marshal(name)
	if err != nil {
		panic(err)
	}
	_, result := jsondata.Parse(context.Background(), testSource, []byte("{"+string(key)+": []}"))
	return result.HasCode(jsondata.E_INVALID_TYPE_TAG)
}

// readPrefix performs Parse's sequence of reads over b with a fresh decoder. It calls Parse only to judge a
// type name, which places no fault.
func readPrefix(b []byte) prefixVerdict {
	dec := json.NewDecoder(bytes.NewReader(b))
	verdict := func(err error) prefixVerdict {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return prefixEnded
		}
		return prefixFailed
	}
	// more stands in for Decoder.More, since a read after More at the end of the input fails as a syntax error
	// and not as running out of input.
	more := func() (bool, bool) {
		rest := bytes.TrimLeft(b[dec.InputOffset():], " \t\r\n")
		if len(rest) == 0 {
			return false, false
		}
		return rest[0] != '}' && rest[0] != ']', true
	}
	nesting := func(tok json.Token) int {
		switch tok {
		case json.Delim('{'), json.Delim('['):
			return 1
		case json.Delim('}'), json.Delim(']'):
			return -1
		}
		return 0
	}

	tok, err := dec.Token()
	if err != nil {
		return verdict(err)
	}
	if tok != json.Delim('{') {
		return prefixComplete
	}
	for {
		next, ok := more()
		if !ok {
			return prefixEnded
		}
		if !next {
			break
		}
		key, err := dec.Token()
		if err != nil {
			return verdict(err)
		}
		if name, _ := key.(string); refusesTypeName(name) {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return verdict(err)
			}
			continue
		}
		open, err := dec.Token()
		if err != nil {
			return verdict(err)
		}
		if open != json.Delim('[') {
			for depth := nesting(open); depth > 0; {
				tok, err := dec.Token()
				if err != nil {
					return verdict(err)
				}
				depth += nesting(tok)
			}
			continue
		}
		for {
			next, ok := more()
			if !ok {
				return prefixEnded
			}
			if !next {
				break
			}
			var obj map[string]any
			if err := dec.Decode(&obj); err != nil {
				if _, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
					continue
				}
				return verdict(err)
			}
		}
		if _, err := dec.Token(); err != nil {
			return verdict(err)
		}
	}
	if _, err := dec.Token(); err != nil {
		return verdict(err)
	}
	return prefixComplete
}

// decodePrefix judges b by decoding it whole as one value.
func decodePrefix(b []byte) prefixVerdict {
	var v json.RawMessage
	err := json.NewDecoder(bytes.NewReader(b)).Decode(&v)
	switch {
	case err == nil:
		return prefixComplete
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return prefixEnded
	}
	return prefixFailed
}

// prefixFault returns the last byte of the shortest prefix of jsonc's rewrite of data, from length from on,
// that judge fails, or len(data) when every prefix only ends. It reports false when the whole rewrite reads.
func prefixFault(t *testing.T, data []byte, from int, judge func([]byte) prefixVerdict) (int, bool) {
	t.Helper()
	trimmed := bytes.TrimPrefix(data, byteOrderMark)
	bom := len(data) - len(trimmed)
	buf := jsonc.ToJSON(trimmed)
	// A failed prefix stays failed however it is extended, so a scan may start at any length that does not
	// fail.
	require.NotEqual(t, prefixFailed, judge(buf[:from]), "the scan's first prefix, %d bytes, already fails", from)
	for n := from + 1; n <= len(buf); n++ {
		if judge(buf[:n]) == prefixFailed {
			return bom + n - 1, true
		}
	}
	if judge(buf) == prefixEnded {
		return len(data), true
	}
	return 0, false
}

// rewriteIsExact reports whether a prefix of jsonc's rewrite of data judges the document itself. A "/" or a
// comma jsonc may blank depends on bytes after it, and a root that is no object is refused by its shape.
func rewriteIsExact(data []byte) bool {
	buf := jsonc.ToJSON(bytes.TrimPrefix(data, byteOrderMark))
	src := bytes.TrimPrefix(data, byteOrderMark)
	if len(buf) != len(src) || bytes.IndexByte(buf, '/') >= 0 {
		return false
	}
	if root := bytes.TrimLeft(buf, " \t\r\n"); len(root) > 0 && bytes.IndexByte([]byte(`["-0123456789tfn`), root[0]) >= 0 {
		return false
	}
	var last byte
	for i, c := range buf {
		if src[i] == ',' && c != ',' || c == ',' && (last == '[' || last == '{') {
			return false
		}
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			last = c
		}
	}
	return true
}

// assertPlacementAgrees checks that the parse reports a decoder fault exactly where the prefix scan finds
// one, and none after it.
func assertPlacementAgrees(t *testing.T, doc []byte, from int, judge func([]byte) prefixVerdict) {
	t.Helper()
	want, faulty := prefixFault(t, doc, from, judge)
	_, result := jsondata.Parse(t.Context(), testSource, doc)
	faults := decoderFaultOffsets(result)
	if !faulty {
		assert.Empty(t, faults, "%q: the scan finds no fault:%s", doc, describe(result))
		return
	}
	assert.Contains(t, faults, want, "%q: the scan finds the fault at byte %d:%s", doc, want, describe(result))
	for issue := range result.Issues() {
		if issue.HasSpan() && issue.Span().Start.Offset > want {
			assert.Fail(t, "an issue past the fault", "%q: %q at byte %d, past the fault at %d", doc, issue.Message(), issue.Span().Start.Offset, want)
		}
	}
}

// The scan decodes every prefix of jsonc's rewrite with encoding/json. The documents are valid ones and every
// single-byte edit of them, less those whose rewrite is not exact.
func TestParse_FaultPlacementAgreesWithAPrefixScan(t *testing.T) {
	t.Parallel()
	// Each document is read on one goroutine, and the detector multiplies each prefix scan.
	raceskip.Skip(t)
	seeds := []struct {
		doc   string
		exact int // the documents rewriteIsExact keeps, so the filter cannot empty the test
	}{
		{`{"A": [{"x": 1}, {"y": [2, {"z": "s"}]}], "B": []}`, 1348},
		{"{\n  \"A\": [\n    {\"k\": \"v\"},\n    {}\n  ]\n}\n", 1060},
		{`{"a b": [{"x": 1}], "A": {"x": [1]}, "A": [null, 5]}`, 1408},
		{"\uFEFF// c\n{\"A\": [/* é */ {\"x\": true}]}", 866},
		{`{"A": [{"s": "\"}{\u00e9"}], "B": [{"n": -1.5e3}]}`, 1387},
		{"{\"A\":\t[{\"f\": false,\r\n\"n\": [0, -0.5e-3, 1E5], \"s\": \"\\b\\u00FF\\t\"}]}", 1784},
	}
	alphabet := []byte{',', ':', '{', '}', '[', ']', '"', '\\', 'x', '1', ' ', '\n', '/', 0x01, 0xff}
	for _, seed := range seeds {
		t.Run(seed.doc, func(t *testing.T) {
			t.Parallel()
			src := []byte(seed.doc)
			docs := [][]byte{src}
			for i := range len(src) + 1 {
				if i < len(src) {
					docs = append(docs, slices.Delete(slices.Clone(src), i, i+1))
				}
				for _, b := range alphabet {
					docs = append(docs, slices.Insert(slices.Clone(src), i, b))
					if i < len(src) && src[i] != b {
						replaced := slices.Clone(src)
						replaced[i] = b
						docs = append(docs, replaced)
					}
				}
			}
			exact := 0
			for _, doc := range docs {
				if rewriteIsExact(doc) {
					exact++
					assertPlacementAgrees(t, doc, 0, decodePrefix)
				}
			}
			assert.Equal(t, seed.exact, exact, "of %d documents", len(docs))
		})
	}
}

// A document the decoder does not refuse ends too soon.
func TestParse_FaultPlacementAgreesAtTheDepthLimit(t *testing.T) {
	t.Parallel()
	// Each document is read on one goroutine, and the detector multiplies each prefix scan.
	raceskip.Skip(t)
	for _, n := range []int{9997, 9998, 9999, 10000, 10001, 10002} {
		for _, shape := range []struct{ name, open string }{
			{"inside an element", `{"A": [{"d": `},
			{"inside a refused name's value", `{"a b": `},
			{"inside a value that is not an array", `{"A": {"d": `},
			{"inside a later element", `{"A": [{}, {"d": `},
			{"inside an element that is an array", `{"A": [`},
			{"under a name valid once its escape is read", `{"\u0041": [`},
		} {
			t.Run(fmt.Sprintf("%s nested %d deep", shape.name, n), func(t *testing.T) {
				t.Parallel()
				// The scan starts short of every shape's limit, the lowest of which is 9,998 brackets.
				assertPlacementAgrees(t, []byte(shape.open+strings.Repeat("[", n)), len(shape.open)+9970, readPrefix)
			})
		}
	}
}
