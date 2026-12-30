package neo4j

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// scalarForm returns raw, a value in the form the validator stores and no list, as the driver's value at an
// alias-resolved constraint. It judges the form and an instant's offset and refuses a nil; bounds,
// members and patterns are the validator's.
func scalarForm(resolved schema.Constraint, raw any) (any, error) {
	kind := resolved.Kind()
	if reflect.ValueOf(raw).Kind() == reflect.Map {
		// Neo4j stores no map as a property value, so no constraint admits one.
		return raw, fmt.Errorf("coerce %s: cannot store %T, a map, as a property value", kind, raw)
	}
	if n, ok := raw.(json.Number); ok {
		// A snapshot keeps as its text only a number no int64 or finite float64 holds.
		return raw, fmt.Errorf("coerce %s: cannot store %s: no driver number holds it", kind, diagnostic.QuoteValue(string(n)))
	}
	//exhaustive:enforce
	switch kind {
	case schema.ConstraintFloat:
		if _, ok := raw.(float64); !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want float64)", kind, raw)
		}
		return raw, nil
	case schema.ConstraintTimestamp:
		v, ok := raw.(string)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want string)", kind, raw)
		}
		t, ok := value.ParseTimestamp(v)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot parse %s as an RFC3339 timestamp", kind, diagnostic.QuoteValue(v))
		}
		_, offset := t.Zone()
		if offset < -maxOffsetSeconds || offset > maxOffsetSeconds {
			return raw, fmt.Errorf("coerce %s: cannot store %s: its UTC offset %s is past the 18 hours the server holds", kind, diagnostic.QuoteValue(v), t.Format("-07:00"))
		}
		return offsetForm(t, offset), nil
	case schema.ConstraintDate:
		v, ok := raw.(string)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want a YYYY-MM-DD string)", kind, raw)
		}
		if t, err := time.Parse(time.DateOnly, v); err == nil {
			return dbtype.Date(t), nil
		}
		return raw, fmt.Errorf("coerce %s: cannot parse %s as a YYYY-MM-DD date", kind, diagnostic.QuoteValue(v))
	case schema.ConstraintInteger:
		if _, ok := raw.(int64); !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want int64)", kind, raw)
		}
		return raw, nil
	case schema.ConstraintString, schema.ConstraintEnum, schema.ConstraintPattern:
		if _, ok := raw.(string); !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want string)", kind, raw)
		}
		return raw, nil
	case schema.ConstraintUUID:
		s, ok := raw.(string)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want string)", kind, raw)
		}
		if _, ok := value.ParseUUID(s); !ok {
			return raw, fmt.Errorf("coerce %s: cannot parse %s as a UUID", kind, diagnostic.QuoteValue(s))
		}
		return raw, nil
	case schema.ConstraintBoolean:
		if _, ok := raw.(bool); !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want bool)", kind, raw)
		}
		return raw, nil
	case schema.ConstraintVector:
		v, ok := raw.([]float64)
		if !ok {
			return raw, fmt.Errorf("coerce %s: cannot use %T (want a list of floats)", kind, raw)
		}
		return vectorForm(v, resolved.(schema.VectorConstraint)) //nolint:errcheck // the one constraint of its kind
	case schema.ConstraintList:
		return raw, fmt.Errorf("coerce %s: cannot use %T (want a list)", kind, raw)
	case schema.ConstraintAlias:
	}
	return raw, fmt.Errorf("coerce: unhandled schema.ConstraintKind %v", kind)
}

// directForm returns the value the validator stores for raw at c, or the validator's refusal.
func directForm(raw any, c schema.Constraint) (any, error) {
	if err := unstorable(c); err != nil {
		return nil, err
	}
	if err := value.Check(raw, c); err != nil {
		return nil, err //nolint:wrapcheck // the validator's message is the refusal, and the caller names the param
	}
	//nolint:wrapcheck // as above
	return value.Coerce(raw, c)
}

// coerceValue returns raw, a value in the form the validator stores, as the driver's value at constraint: the
// one rule the write path and [CoerceParams] share. Both refuse an [unstorable] type first.
func coerceValue(constraint schema.Constraint, raw any) (any, error) {
	var cv any
	var err error
	if slice, ok := raw.([]any); ok {
		cv, err = coerceSlice(slice, constraint)
	} else {
		cv, err = scalarForm(schema.ResolveAlias(constraint), raw)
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
		return nil, fmt.Errorf("param type %s: %w", diagnostic.QuoteValue(key), err)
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
	if constraint == nil {
		return val, nil
	}
	held, err := directForm(val, constraint)
	if err != nil {
		return nil, fmt.Errorf("param %s: %w", diagnostic.QuoteValue(key), markUnrepresentable(err))
	}
	cv, err := coerceValue(constraint, held)
	if err != nil {
		return nil, fmt.Errorf("param %s: %w", diagnostic.QuoteValue(key), err)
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
