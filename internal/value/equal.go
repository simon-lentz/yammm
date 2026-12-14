package value

import (
	"reflect"

	"github.com/simon-lentz/yammm/immutable"
)

// Equal reports whether a and b are the same value, and never errors. Two values [Order] ranks are equal when
// it ranks them together, so 1 == 1.0 and NaN == NaN. Two maps are equal when they hold the same keys with
// equal values, and two lists when their elements are pairwise equal. A value that holds none ([Absent])
// equals only another such value, and a value nothing here can read equals nothing.
func Equal(a, b any) bool {
	if a == nil || b == nil {
		return Absent(a) && Absent(b)
	}
	as, bs := TypeStrata(a), TypeStrata(b)
	if as == NilStrata || bs == NilStrata {
		return as == bs
	}
	if as != InvalidStrata && bs != InvalidStrata {
		if as == SliceStrata && bs == SliceStrata {
			an, aAt := sliceAccessor(a)
			bn, bAt := sliceAccessor(b)
			if an != bn {
				return false
			}
			for i := range an {
				if !Equal(aAt(i), bAt(i)) {
					return false
				}
			}
			return true
		}
		cmp, err := Order(a, b)
		return err == nil && cmp == 0
	}
	if !isMap(a) || !isMap(b) || mapLen(a) != mapLen(b) {
		return false
	}
	equal := true
	rangeMap(a, func(k string, av any) bool {
		bv, ok := mapLookup(b, k)
		if !ok || !Equal(av, bv) {
			equal = false
			return false
		}
		return true
	})
	return equal
}

// isMap reports whether v is a map shape [Equal] reads: an [immutable.Properties] or a string-keyed Go map.
func isMap(v any) bool {
	switch v.(type) {
	case immutable.Properties, map[string]any:
		return true
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String
}

func mapLen(v any) int {
	switch m := v.(type) {
	case immutable.Properties:
		return m.Len()
	case map[string]any:
		return len(m)
	}
	return reflect.ValueOf(v).Len()
}

func mapLookup(v any, key string) (any, bool) {
	switch m := v.(type) {
	case immutable.Properties:
		val, ok := m.Get(key)
		return val.Any(), ok
	case map[string]any:
		val, ok := m[key]
		return val, ok
	}
	// MapIndex refuses a plain string against a named key type.
	m := reflect.ValueOf(v)
	rv := m.MapIndex(reflect.ValueOf(key).Convert(m.Type().Key()))
	if !rv.IsValid() {
		return nil, false
	}
	return rv.Interface(), true
}

func rangeMap(v any, yield func(string, any) bool) {
	switch m := v.(type) {
	case immutable.Properties:
		for k, val := range m.All() {
			if !yield(k, val.Any()) {
				return
			}
		}
	case map[string]any:
		for k, val := range m {
			if !yield(k, val) {
				return
			}
		}
	default:
		for it := reflect.ValueOf(v).MapRange(); it.Next(); {
			if !yield(it.Key().String(), it.Value().Interface()) {
				return
			}
		}
	}
}
