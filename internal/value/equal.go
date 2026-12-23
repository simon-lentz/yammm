package value

import (
	"hash/maphash"
	"math"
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

// Hash writes v to h so that two values [Equal] finds equal give one hash.
func Hash(h *maphash.Hash, v any) {
	strata := TypeStrata(v)
	maphash.WriteComparable(h, strata)
	switch strata {
	case BoolStrata:
		b, _ := GetBool(v)
		maphash.WriteComparable(h, b)
	case NumericStrata:
		hashNumber(h, v)
	case StringStrata:
		s, _ := GetString(v)
		maphash.WriteComparable(h, s)
	case SliceStrata:
		n, at := sliceAccessor(v)
		maphash.WriteComparable(h, n)
		for i := range n {
			Hash(h, at(i))
		}
	case InvalidStrata:
		if isMap(v) {
			hashMap(h, v)
		}
	}
}

// hashNumber writes one number for every form of it: an int64 where one holds it, and otherwise the nearest
// float64. NaN is written as a bool, since maphash gives each NaN a hash of its own.
func hashNumber(h *maphash.Hash, v any) {
	if i, ok := GetInt64(v); ok {
		maphash.WriteComparable(h, i)
		return
	}
	f, ok := nearestFloat(v)
	switch {
	case !ok || math.IsNaN(f):
		maphash.WriteComparable(h, ok)
	case f == math.Trunc(f) && f >= -1<<63 && f < 1<<63:
		maphash.WriteComparable(h, int64(f))
	default:
		maphash.WriteComparable(h, f)
	}
}

// hashMap sums its members' hashes, since a map has no order.
func hashMap(h *maphash.Hash, v any) {
	var (
		sum uint64
		m   maphash.Hash
	)
	m.SetSeed(h.Seed())
	rangeMap(v, func(k string, member any) bool {
		m.Reset()
		maphash.WriteComparable(&m, k)
		Hash(&m, member)
		sum += m.Sum64()
		return true
	})
	maphash.WriteComparable(h, sum)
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
