package mapping

import (
	"slices"
	"strconv"
	"strings"
)

// Key encodes segments into a string no other segment list can produce, by writing each segment's byte length
// and a colon ahead of it. A separator join would not do: Neo4j accepts any property name in backticks, so
// one property named "a,b" would encode as the two properties a and b.
func Key(segments ...string) string {
	var b strings.Builder
	n := 0
	for _, s := range segments {
		n += len(s) + 3
	}
	b.Grow(n)
	for _, s := range segments {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
	}
	return b.String()
}

// ConstraintKey is a constraint's identity: its label, its remote type and the set of its properties.
func ConstraintKey(label, remoteType string, properties []string) string {
	props := slices.Sorted(slices.Values(properties))
	return Key(append([]string{label, remoteType}, props...)...)
}

// IndexKey is an index's identity: its label, its remote type and its properties in order, since the order of
// a composite index is significant.
func IndexKey(label, remoteType string, properties []string) string {
	return Key(append([]string{label, remoteType}, properties...)...)
}
