package snapshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
)

// decodeHeader reads and validates the header and the types table. A JSON fault is returned, and any other is
// collected.
func (sd *streamDecoder) decodeHeader() error {
	var input io.Reader
	if sd.reader != nil {
		input = sd.reader
	} else {
		input = bytes.NewReader(sd.data)
	}
	dec := json.NewDecoder(input)
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("expected JSON object: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("expected JSON object, got %s", diagnostic.CutValue(fmt.Sprint(tok)))
	}

	tok, err = dec.Token()
	if err != nil {
		return fmt.Errorf("expected first key: %w", err)
	}
	firstKey, ok := tok.(string)
	if !ok || firstKey != "yammm_snapshot" {
		// Returned and not collected: each caller collects the returned error once.
		return fmt.Errorf("yammm_snapshot must be the first key in the top-level object; got %s", diagnostic.QuoteValue(firstKey))
	}

	// The decoder stands just past the key's closing quote, before its colon.
	keyEnd := dec.InputOffset()
	if err := dec.Decode(&sd.header); err != nil {
		return fmt.Errorf("failed to decode header: %w", err)
	}
	sd.bodyOffset = dec.InputOffset()
	if sd.data != nil {
		sd.headerOffset = valueStart(sd.data, keyEnd)
	}

	if iss, ok := acceptVersion(sd.header.Version); !ok {
		sd.collector.Collect(iss)
		return nil
	}

	// Judged after the version, since an unknown version is refused for its version alone. Collected, so the
	// header's other faults are reported beside it.
	createdAt, err := parseCreatedAt(sd.header.CreatedAt)
	if err != nil {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED, err.Error()).Build())
	}
	sd.createdAt = createdAt

	if sd.header.Features == nil {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
			"features field is required (use empty array [] for V1)").Build())
		return nil
	}
	for _, f := range sd.header.Features {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_UNSUPPORTED_FEATURE,
			"unrecognized feature "+diagnostic.QuoteValue(f)).
			WithDetail(diagnostic.DetailKeyFeature, f).
			Build())
	}

	// A read that trusts the body refuses an algorithm it cannot check. A header-only read draws nothing, and
	// [Header.SchemaHashMatches] then reports false.
	if sd.header.SchemaHashAlgorithm != schema.StructuralHashVersion && !sd.loadCfg.headerOnly {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM,
			fmt.Sprintf("unrecognized schema hash algorithm version %d; the document cannot be checked against a schema", sd.header.SchemaHashAlgorithm)).
			WithDetail(diagnostic.DetailKeyHashAlgorithm, strconv.Itoa(sd.header.SchemaHashAlgorithm)).
			Build())
	}

	if !sd.schema.IsZero() && sd.header.SchemaHashAlgorithm == schema.StructuralHashVersion {
		expectedHash := schema.StructuralHash(sd.schema)
		if expectedHash != sd.header.SchemaHash {
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_INCOMPATIBLE_SCHEMA,
				"schema structural hash mismatch for "+diagnostic.QuoteValue(sd.header.SchemaName)).
				WithDetail(diagnostic.DetailKeyExpectedHash, expectedHash).
				WithDetail(diagnostic.DetailKeyGotHash, sd.header.SchemaHash).
				WithDetail(diagnostic.DetailKeySchemaName, sd.header.SchemaName).
				Build())
		}
	}

	for dec.More() {
		tok, err = dec.Token()
		if err != nil {
			return fmt.Errorf("expected key: %w", err)
		}
		key, ok := tok.(string)
		if ok && key == "types" {
			if err := dec.Decode(&sd.typeTable); err != nil {
				return fmt.Errorf("failed to decode types table: %w", err)
			}
			sd.typesEnd = dec.InputOffset()
			sd.resolveTypeTable()
			return nil
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return fmt.Errorf("failed to skip key %s: %w", diagnostic.QuoteValue(key), err)
		}
	}

	return errors.New("types key not found in document")
}

// parseCreatedAt reads a header's created_at. An absent or null one states none.
func parseCreatedAt(raw json.RawMessage) (time.Time, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return time.Time{}, fmt.Errorf("created_at %s is not a string", diagnostic.CutValue(string(raw)))
	}
	t, err := createdAtTime(text)
	if err != nil {
		return time.Time{}, fmt.Errorf("created_at %s %w", diagnostic.QuoteValue(text), err)
	}
	return t, nil
}

// rfc3339DateTime is RFC 3339's date-time production (section 5.6). Its groups are the year, month, day,
// hour, minute, second, offset hour and offset minute.
var rfc3339DateTime = regexp.MustCompile(
	`^(\d{4})-(\d{2})-(\d{2})[Tt](\d{2}):(\d{2}):(\d{2})(?:\.\d+)?(?:[Zz]|[+-](\d{2}):(\d{2}))$`)

// createdAtTime returns the time text states, or an error that completes "created_at <text> ...". The pattern
// is needed because time.Parse accepts a one-digit hour, a comma before the fraction and an offset of 24
// hours.
func createdAtTime(text string) (time.Time, error) {
	m := rfc3339DateTime.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, errors.New("is not an RFC 3339 time")
	}
	limits := []struct {
		field string
		max   int
	}{{m[7], 23}, {m[8], 59}}
	for _, l := range limits {
		if n, err := strconv.Atoi(l.field); err == nil && n > l.max {
			return time.Time{}, errors.New("is not an RFC 3339 time")
		}
	}
	if m[6] == "60" {
		// RFC 3339 allows a 60th second at 23:59 UTC alone.
		if t, err := time.Parse(time.RFC3339, strings.ToUpper(text[:17]+"59"+text[19:])); err != nil || t.UTC().Hour() != 23 || t.UTC().Minute() != 59 {
			return time.Time{}, errors.New("is not an RFC 3339 time")
		}
		return time.Time{}, errors.New("states a leap second, which a time.Time cannot hold")
	}
	t, err := time.Parse(time.RFC3339Nano, strings.ToUpper(text))
	if err != nil {
		return time.Time{}, errors.New("is not an RFC 3339 time")
	}
	if t.IsZero() {
		return time.Time{}, errors.New("states the zero time, which reads as no created_at; omit the member to state none")
	}
	if _, offset := t.Zone(); offset == 0 {
		t = t.UTC()
	}
	return t, nil
}

// valueStart returns the offset of the value after an object key whose closing quote ends at keyEnd.
func valueStart(data []byte, keyEnd int64) int64 {
	i := keyEnd
	for i < int64(len(data)) && (isJSONSpace(data[i]) || data[i] == ':') {
		i++
	}
	return i
}

func isJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}
