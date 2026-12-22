package value

import (
	"fmt"
	"reflect"
	"time"

	"github.com/google/uuid"
	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/schema"
)

// Canonical returns val in the one stored representation c defines: a Timestamp as RFC 3339 text, a UUID as
// hyphenated lower-case text, a Date as YYYY-MM-DD in the value's own location, and a List of one of those as
// a fresh []any. Every other kind, and a value that holds none ([Absent]), passes through. On error the
// returned value is val unchanged, so a caller may ignore the error and use it. A Timestamp drops an offset's
// seconds, and one at a UTC offset of 24 hours or more is refused.
func Canonical(val any, c schema.Constraint) (any, error) {
	if Absent(val) {
		return val, nil
	}
	resolved := schema.ResolveAlias(c)
	//exhaustive:enforce
	switch resolved.Kind() {
	case schema.ConstraintTimestamp:
		return canonicalTimestamp(val)
	case schema.ConstraintUUID:
		return canonicalUUID(val)
	case schema.ConstraintDate:
		return canonicalDate(val)
	case schema.ConstraintList:
		return canonicalList(val, as[schema.ListConstraint](resolved).Element())
	case schema.ConstraintString, schema.ConstraintInteger, schema.ConstraintFloat,
		schema.ConstraintBoolean, schema.ConstraintEnum, schema.ConstraintPattern,
		schema.ConstraintVector, schema.ConstraintAlias:
	}
	return val, nil
}

func canonicalTimestamp(val any) (any, error) {
	// A time.Time is judged as its rendered text, so both forms of one instant reach one spelling.
	t, isTime := val.(time.Time)
	s, isText := GetString(val)
	switch {
	case isTime:
		s = t.Format(timestampLayout)
	case !isText:
		return val, fmt.Errorf("value: cannot canonicalize %T as a Timestamp (want a string or time.Time)", val)
	}
	var buf [timestampTextSize]byte
	stored, ok := storedTimestamp(buf[:0], s)
	switch {
	case ok && s == string(stored):
		// Returned as given, which saves the copy.
		return s, nil
	case ok:
		return string(stored), nil
	case isTime:
		return val, fmt.Errorf("value: a time.Time renders as %s, which is no RFC 3339 timestamp", diagnostic.QuoteValue(s))
	}
	return val, fmt.Errorf("value: %s is not an RFC 3339 timestamp", diagnostic.QuoteValue(s))
}

// timestampTextSize holds a Timestamp's stored text on the stack: no stored text is longer than its layout.
const timestampTextSize = len(timestampLayout)

// storedTimestamp appends to buf the text a Timestamp stores for s, and reports whether s is stored. It
// refuses text [ParseTimestamp] does not read, and an offset hour of 24, which [time.Time.AppendText] does
// not write.
func storedTimestamp(buf []byte, s string) ([]byte, bool) {
	t, ok := ParseTimestamp(s)
	if !ok {
		return buf, false
	}
	stored, err := t.AppendText(buf)
	return stored, err == nil
}

// DateText returns t in the text a Date stores, and reports whether that text reads back as a date. A year
// outside 0 to 9999 renders as text that does not.
func DateText(t time.Time) (string, bool) {
	s := t.Format(time.DateOnly)
	_, err := time.Parse(time.DateOnly, s)
	return s, err == nil
}

// timestampLayout is the text [time.Time.AppendText] writes. [time.RFC3339] carries no fraction: it would
// truncate a sub-second value and move that instance's primary key.
const timestampLayout = time.RFC3339Nano

// ParseTimestamp reads s as the [time.RFC3339] layout does, with or without fractional seconds. That layout
// takes a comma before the fraction, a one-digit hour, an offset minute of 60 and an offset hour of 24, and
// no lower-case t or z and no leap second. It reads in UTC, where [time.Parse] can give the host's location,
// so one text gives one instant in one location on every host.
func ParseTimestamp(s string) (time.Time, bool) {
	t, err := time.ParseInLocation(time.RFC3339, s, time.UTC)
	return t, err == nil
}

// ParseUUID reads s as a UUID's text: the hyphenated form, that form between braces or after "urn:uuid:", or
// 32 hex digits, in either case. [uuid.Parse] alone reads any 38 bytes that hold a UUID between two bytes it
// does not check.
func ParseUUID(s string) (uuid.UUID, bool) {
	if uuid.Validate(s) != nil {
		return uuid.Nil, false
	}
	u, err := uuid.Parse(s)
	return u, err == nil
}

func canonicalUUID(val any) (any, error) {
	if u, ok := val.(uuid.UUID); ok {
		return u.String(), nil
	}
	s, ok := GetString(val)
	if !ok {
		return val, fmt.Errorf("value: cannot canonicalize %T as a UUID (want a string or uuid.UUID)", val)
	}
	u, ok := ParseUUID(s)
	if !ok {
		return val, fmt.Errorf("value: %s is not a UUID", diagnostic.QuoteValue(s))
	}
	return u.String(), nil
}

// canonicalDate renders a time.Time in its own location, so the calendar day is the one the caller built: an
// instant at 00:30 +02:00 is the 19th, and the same instant written 22:30Z is the 18th.
func canonicalDate(val any) (any, error) {
	if t, ok := val.(time.Time); ok {
		s, readsBack := DateText(t)
		if !readsBack {
			return val, fmt.Errorf("value: a time.Time renders as %s, which is no YYYY-MM-DD date", diagnostic.QuoteValue(s))
		}
		return s, nil
	}
	s, ok := GetString(val)
	if !ok {
		return val, fmt.Errorf("value: cannot canonicalize %T as a Date (want a string or time.Time)", val)
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return val, fmt.Errorf("value: %s is not a YYYY-MM-DD date", diagnostic.QuoteValue(s))
	}
	return t.Format(time.DateOnly), nil
}

// canonicalList returns a list whose element kind has no canonical form as it arrived, so a caller's slice
// type survives.
func canonicalList(val any, elem schema.Constraint) (any, error) {
	if !Canonicalizes(elem) {
		return val, nil
	}
	elems, ok := ListElems(val)
	if !ok {
		return val, fmt.Errorf("value: cannot canonicalize %T as a list (want a slice)", val)
	}
	out := make([]any, len(elems))
	for i, e := range elems {
		c, err := Canonical(e, elem)
		if err != nil {
			return val, fmt.Errorf("element [%d]: %w", i, err)
		}
		out[i] = c
	}
	return out, nil
}

// Canonicalizes reports whether c names a kind [Canonical] rewrites.
func Canonicalizes(c schema.Constraint) bool {
	resolved := schema.ResolveAlias(c)
	switch resolved.Kind() {
	case schema.ConstraintTimestamp, schema.ConstraintUUID, schema.ConstraintDate:
		return true
	case schema.ConstraintList:
		return Canonicalizes(as[schema.ListConstraint](resolved).Element())
	default:
		return false
	}
}

// ListElems reads val as a list: a non-nil []any as it is, not copied, an [immutable.Slice] as its unwrapped
// elements, and any other non-nil slice elementwise. Anything else is not a list: a value that holds none
// ([Absent]), and a Go array, which is how a scalar can be carried (uuid.UUID is [16]byte).
func ListElems(val any) ([]any, bool) {
	switch v := val.(type) {
	case []any:
		return v, v != nil
	case immutable.Slice:
		if immutable.IsNilContainer(val) {
			return nil, false
		}
		elems := make([]any, v.Len())
		for i := range elems {
			elems[i] = v.At(i).Any()
		}
		return elems, true
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() != reflect.Slice || rv.IsNil() {
		return nil, false
	}
	elems := make([]any, rv.Len())
	for i := range elems {
		elems[i] = rv.Index(i).Interface()
	}
	return elems, true
}
