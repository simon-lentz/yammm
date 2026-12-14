package value

import (
	"encoding/json"
)

// Kind is the semantic kind of a runtime value.
type Kind int

const (
	// UnspecifiedKind is a value of no scalar kind.
	UnspecifiedKind Kind = iota
	// StringKind is a string.
	StringKind
	// IntKind is an integer.
	IntKind
	// FloatKind is a float, whole or not.
	FloatKind
	// BoolKind is a boolean.
	BoolKind
)

func (k Kind) String() string {
	switch k {
	case UnspecifiedKind:
		return "UnspecifiedKind"
	case StringKind:
		return "StringKind"
	case IntKind:
		return "IntKind"
	case FloatKind:
		return "FloatKind"
	case BoolKind:
		return "BoolKind"
	default:
		return "UnknownKind"
	}
}

// Classify returns a scalar's [Kind] and its value as [Scalar] reads it. A json.Number is judged by its
// spelling: an integer literal is an IntKind int64, or the json.Number itself when no int64 holds it, and any
// other literal a finite float64 holds is a FloatKind float64, whole or not. Every other value is
// UnspecifiedKind, a time.Time, a uuid.UUID and a list of any element type among them, with a nil value when
// it holds none ([Absent]).
func Classify(val any) (Kind, any) {
	switch v := val.(type) {
	case nil:
		return UnspecifiedKind, nil
	case bool:
		return BoolKind, v
	case string:
		return StringKind, v
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, uintptr:
		return IntKind, v
	case float32, float64:
		return FloatKind, v
	}
	held, ok := Scalar(val)
	if !ok {
		return UnspecifiedKind, val
	}
	switch v := held.(type) {
	case nil:
		return UnspecifiedKind, nil
	case json.Number:
		return classifyNumber(v)
	case bool:
		return BoolKind, held
	case string:
		return StringKind, held
	case int64, uint64:
		return IntKind, held
	case float32, float64:
		return FloatKind, held
	}
	return UnspecifiedKind, val
}

// classifyNumber is [Classify] over a JSON number literal.
func classifyNumber(v json.Number) (Kind, any) {
	if IsIntegerLiteral(v) {
		if n, err := v.Int64(); err == nil {
			return IntKind, n
		}
		return IntKind, v
	}
	if n, err := v.Float64(); err == nil {
		return FloatKind, n
	}
	return UnspecifiedKind, v
}
