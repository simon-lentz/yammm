package cypher

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/internal/mapping"
)

// A kind the list lacks is one whose remote constraints the diff does not recognise. The sweep spans
// negatives, so a kind placed below ConstraintUnique is found too.
func TestConstraintKind_EnumerationIsComplete(t *testing.T) {
	t.Parallel()
	const sweep = 64
	for i := -sweep; i < sweep; i++ {
		k := ConstraintKind(i)
		if constraintKindToRemoteType(k) == mapping.UnknownRemoteType {
			continue
		}
		if !slices.Contains(allConstraintKinds, k) {
			t.Errorf("ConstraintKind %d maps to %q but is missing from allConstraintKinds",
				k, constraintKindToRemoteType(k))
		}
	}
	for _, k := range allConstraintKinds {
		if constraintKindToRemoteType(k) == mapping.UnknownRemoteType {
			t.Errorf("allConstraintKinds contains ConstraintKind %d, which has no remote type", k)
		}
	}
}

// mappedIndexKinds returns every kind indexKindToRemoteType maps, over a range far wider than the enum.
func mappedIndexKinds(t *testing.T) []IndexKind {
	t.Helper()
	const sweep = 64
	var mapped []IndexKind
	for i := -sweep; i < sweep; i++ {
		if k := IndexKind(i); indexKindToRemoteType(k) != mapping.UnknownRemoteType {
			mapped = append(mapped, k)
		}
	}
	if len(mapped) == 0 {
		t.Fatal("the sweep found no mapped kinds; indexKindToRemoteType or mapping.UnknownRemoteType changed shape")
	}
	return mapped
}

// Two kinds sharing one string would let a remote index of one match a desired index of the other.
func TestIndexKind_RemoteTypesAreDistinct(t *testing.T) {
	t.Parallel()
	seen := make(map[string]IndexKind)
	for _, k := range mappedIndexKinds(t) {
		rt := indexKindToRemoteType(k)
		if prev, dup := seen[rt]; dup {
			t.Errorf("IndexKind %d and %d both map to %q", prev, k, rt)
		}
		seen[rt] = k
	}
}

// A type the list omits is invisible to the diff, and a listed type no kind emits makes the diff drop every
// owned remote index of that type.
func TestIndexKind_RemoteTypesAreDeclarable(t *testing.T) {
	t.Parallel()
	var emitted []string
	for _, k := range mappedIndexKinds(t) {
		emitted = append(emitted, indexKindToRemoteType(k))
	}
	slices.Sort(emitted)
	if declarable := slices.Sorted(slices.Values(mapping.IndexTypes())); !slices.Equal(emitted, declarable) {
		t.Errorf("the index kinds emit %q, and mapping.IndexTypes lists %q", emitted, declarable)
	}
}

// A type the list omits is never paired with its row, and a listed type no kind emits makes the diff drop
// every owned remote constraint of that type.
func TestConstraintKind_RemoteTypesAreDeclarable(t *testing.T) {
	t.Parallel()
	var emitted []string
	for _, k := range allConstraintKinds {
		emitted = append(emitted, constraintKindToRemoteType(k))
	}
	slices.Sort(emitted)
	if declarable := slices.Sorted(slices.Values(mapping.DeclarableConstraintTypes(false))); !slices.Equal(emitted, declarable) {
		t.Errorf("the constraint kinds emit %q, and the Enterprise declarable types are %q", emitted, declarable)
	}
	if got, want := mapping.DeclarableConstraintTypes(true), []string{ConstraintUnique.String()}; !slices.Equal(got, want) {
		t.Errorf("the Community declarable types are %q, want %q", got, want)
	}
}

func TestKinds_TheZeroValueNamesNoKind(t *testing.T) {
	t.Parallel()
	if got := ConstraintKind(0).String(); got != "ConstraintKind(0)" {
		t.Errorf("ConstraintKind(0).String() = %q, want ConstraintKind(0)", got)
	}
	if got := IndexKind(0).String(); got != "IndexKind(0)" {
		t.Errorf("IndexKind(0).String() = %q, want IndexKind(0)", got)
	}
	if slices.Contains(allConstraintKinds, 0) || indexKindToRemoteType(0) != mapping.UnknownRemoteType {
		t.Error("the zero kind maps to a remote type")
	}
}
