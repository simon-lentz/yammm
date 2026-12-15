package neo4j

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"
	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// coerceScalar returns raw, a value in the form the validator stores, as the driver's value at constraint. It
// judges the form and an instant's offset, and leaves bounds, members and patterns to the validator.
func coerceScalar(constraint schema.Constraint, raw any) (any, error) {
	// The driver packs a nil slice as an empty list, so it must reach the driver as nil.
	if value.Absent(raw) {
		//nolint:nilnil // a value that holds none coerces to nil with no error: it is an absent property, not a failure
		return nil, nil
	}
	if constraint == nil {
		return raw, nil
	}
	resolved := schema.ResolveAlias(constraint)
	// A property type Neo4j cannot store is refused first, whatever the value.
	if err := nestedCollection(resolved); err != nil {
		return raw, err
	}
	return scalarForm(resolved, raw)
}

const storedUUIDLen = len("12345678-1234-1234-1234-123456789abc")

// scalarForm is [coerceScalar] at an alias-resolved constraint that is no nested collection. It refuses a
// nil, so a list element that holds none is refused.
func scalarForm(resolved schema.Constraint, raw any) (any, error) {
	kind := resolved.Kind()
	if reflect.ValueOf(raw).Kind() == reflect.Map {
		// Neo4j stores no map as a property value, so no constraint admits one.
		return raw, fmt.Errorf("coerce %s: cannot store %T, a map, as a property value", kind, raw)
	}
	//exhaustive:enforce
	switch kind {
	case schema.KindFloat:
		if _, ok := raw.(float64); !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want float64)", kind, raw)
		}
		return raw, nil
	case schema.KindTimestamp:
		v, ok := raw.(string)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want string)", kind, raw)
		}
		t, ok := value.ParseTimestamp(v)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot parse %s as an RFC3339 timestamp", kind, diag.QuoteValue(v))
		}
		_, offset := t.Zone()
		if offset < -maxOffsetSeconds || offset > maxOffsetSeconds {
			return raw, fmt.Errorf("coerce %s: cannot store %s: its UTC offset %s is past the 18 hours the server holds", kind, diag.QuoteValue(v), t.Format("-07:00"))
		}
		var buf [len(time.RFC3339Nano)]byte
		if stored := t.AppendFormat(buf[:0], time.RFC3339Nano); string(stored) != v {
			return raw, fmt.Errorf("coerce %s: %s is not in its stored form %s", kind, diag.QuoteValue(v), diag.QuoteValue(string(stored)))
		}
		return offsetForm(t, offset), nil
	case schema.KindDate:
		v, ok := raw.(string)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want a YYYY-MM-DD string)", kind, raw)
		}
		if t, err := time.Parse(time.DateOnly, v); err == nil {
			return dbtype.Date(t), nil
		}
		return raw, fmt.Errorf("coerce %s: cannot parse %s as a YYYY-MM-DD date", kind, diag.QuoteValue(v))
	case schema.KindInteger:
		if _, ok := raw.(int64); !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want int64)", kind, raw)
		}
		return raw, nil
	case schema.KindString, schema.KindEnum, schema.KindPattern:
		if _, ok := raw.(string); !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want string)", kind, raw)
		}
		return raw, nil
	case schema.KindUUID:
		s, ok := raw.(string)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want string)", kind, raw)
		}
		id, ok := value.ParseUUID(s)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot parse %s as a UUID", kind, diag.QuoteValue(s))
		}
		if len(s) != storedUUIDLen || strings.ToLower(s) != s {
			return raw, fmt.Errorf("coerce %s: %s is not in its stored form %s", kind, diag.QuoteValue(s), diag.QuoteValue(id.String()))
		}
		return raw, nil
	case schema.KindBoolean:
		if _, ok := raw.(bool); !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want bool)", kind, raw)
		}
		return raw, nil
	case schema.KindVector:
		if _, ok := raw.([]float64); !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want a list of floats)", kind, raw)
		}
		return raw, nil
	case schema.KindList:
		return raw, fmt.Errorf("coerce %s: cannot use %T (want a list)", kind, raw)
	case schema.KindAlias:
		return raw, nil
	default:
		return raw, fmt.Errorf("coerce: unhandled schema.ConstraintKind %v", kind)
	}
}

// directForm returns the value the validator stores for raw at c, or the validator's refusal.
func directForm(raw any, c schema.Constraint) (any, error) {
	if c == nil {
		return raw, nil
	}
	if err := nestedCollection(c); err != nil {
		return nil, err
	}
	if err := value.Check(raw, c); err != nil {
		return nil, err //nolint:wrapcheck // the validator's message is the refusal, and the caller names the param
	}
	//nolint:wrapcheck // as above
	return value.Coerce(raw, c)
}

// coerceValue returns raw, a value in the form the validator stores, as the driver's value at constraint: the
// one rule the write path and [CoerceParams] share. A nil constraint passes the value through.
func coerceValue(constraint schema.Constraint, raw any) (any, error) {
	if constraint == nil {
		return raw, nil
	}
	var cv any
	var err error
	if slice, ok := raw.([]any); ok {
		cv, err = coerceSlice(slice, constraint)
	} else {
		cv, err = coerceScalar(constraint, raw)
	}
	return cv, markUnrepresentable(err)
}

// ParamTypes maps a Cypher parameter name to the schema constraint its value must satisfy. [CoerceParams]
// judges every constraint, that of a key no param holds included. [ParamTypesForType] derives one from a
// schema type.
type ParamTypes map[string]schema.Constraint

// CoerceParams coerces each value of params at its key's constraint in types, as the package doc's Parameter
// Coercion section states. A value that holds none is returned as nil at every key, and any other value under
// a key absent from types passes through. params is one flat map and is not mutated, but the result can share
// storage with its values, and an empty params is returned as-is. An error names the first offending key in
// sorted order: one whose constraint [schema.CheckConstraint] refuses, then one whose value is refused, which
// matches [ErrUnrepresentable].
func CoerceParams(params map[string]any, types ParamTypes) (map[string]any, error) {
	if key, err := firstRefusedType(types); err != nil {
		return nil, fmt.Errorf("param type %s: %w", diag.QuoteValue(key), err)
	}
	if len(params) == 0 {
		return params, nil
	}
	out := make(map[string]any, len(params))
	for _, k := range slices.Sorted(maps.Keys(params)) {
		cv, err := coerceParam(k, params[k], types)
		if err != nil {
			return nil, err
		}
		out[k] = cv
	}
	return out, nil
}

// firstRefusedType returns the first key in sorted order whose constraint [schema.CheckConstraint] refuses,
// with that error.
func firstRefusedType(types ParamTypes) (string, error) {
	var (
		first    string
		firstErr error
	)
	for k, c := range types {
		if c == nil || (firstErr != nil && k >= first) {
			continue
		}
		if err := schema.CheckConstraint(c); err != nil {
			first, firstErr = k, err
		}
	}
	return first, firstErr
}

func coerceParam(key string, val any, types ParamTypes) (any, error) {
	if value.Absent(val) {
		//nolint:nilnil // a val that holds none coerces to nil with no error: it is a valid absent val, not a failure
		return nil, nil
	}
	constraint := types[key]
	held, err := directForm(val, constraint)
	if err != nil {
		return nil, fmt.Errorf("param %s: %w", diag.QuoteValue(key), markUnrepresentable(err))
	}
	cv, err := coerceValue(constraint, held)
	if err != nil {
		return nil, fmt.Errorf("param %s: %w", diag.QuoteValue(key), err)
	}
	return cv, nil
}

// ParamTypesForType returns the constraint of each of t's properties, own and inherited, by property name. A
// zero t gives an empty map. A param that carries a property under another name, as a batched merge row
// carries `key_id` for `id`, needs an entry the caller adds.
func ParamTypesForType(t schema.Type) ParamTypes {
	if t.IsZero() {
		return ParamTypes{}
	}
	pt := make(ParamTypes)
	for p := range t.AllProperties() {
		pt[p.Name()] = p.Constraint()
	}
	return pt
}

// driverOffsetZoneName is the driver's own location name for an instant it sends as an offset. The driver
// sends a time.Time under its location's name when that name loads as a zone, and no zone has this name.
const driverOffsetZoneName = "Offset"

// maxOffsetSeconds is the widest UTC offset the server holds in a ZONED DATETIME, 18 hours either way. The
// server refuses a wider one with an error that names no property.
const maxOffsetSeconds = 18 * 60 * 60

// offsetForm puts t in the driver's offset location, so it reaches the server as its offset. The server holds
// one instant under a zone name and under that zone's offset as two unequal values.
func offsetForm(t time.Time, offset int) time.Time {
	if offset == 0 {
		return t.In(offsetZero)
	}
	return t.In(time.FixedZone(driverOffsetZoneName, offset))
}

// offsetZero is built once: most instants are UTC, and building a location allocates.
var offsetZero = time.FixedZone(driverOffsetZoneName, 0)
