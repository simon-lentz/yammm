package value

import (
	"encoding/json"
	"reflect"

	"github.com/simon-lentz/yammm/immutable"
)

// The strata rank a value's type, lowest first. InvalidStrata is a type the order does not rank.
const (
	InvalidStrata = iota
	NilStrata
	BoolStrata
	NumericStrata
	StringStrata
	SliceStrata
)

// TypeStrata returns the strata of a's type: NilStrata for a value that holds none ([Absent]), and a scalar's
// by the form [Scalar] reads it in. InvalidStrata is every type with no category: a pointer, a non-nil map, a
// struct other than an [immutable.Slice], and a json.Number that is no JSON number literal.
func TypeStrata(a any) int {
	if a == nil {
		return NilStrata
	}
	// Predeclared types first: they answer without reflect.
	switch x := a.(type) {
	case bool:
		return BoolStrata
	case int, int8, int16, int32, int64:
		return NumericStrata
	case uint, uint8, uint16, uint32, uint64, uintptr:
		return NumericStrata
	case float32, float64:
		return NumericStrata
	case string:
		return StringStrata
	case json.Number:
		if !IsNumberLiteral(x) {
			return InvalidStrata
		}
		return NumericStrata
	case immutable.Slice:
		if immutable.IsNilContainer(a) {
			return NilStrata
		}
		return SliceStrata
	}
	return strataOfKind(a)
}

func strataOfKind(a any) int {
	if immutable.IsNilContainer(a) {
		return NilStrata
	}
	rv := reflect.ValueOf(a)
	if isNil(rv) {
		return NilStrata
	}
	switch rv.Kind() {
	case reflect.Bool:
		return BoolStrata
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return NumericStrata
	case reflect.String:
		return StringStrata
	case reflect.Slice:
		return SliceStrata
	}
	return InvalidStrata
}
