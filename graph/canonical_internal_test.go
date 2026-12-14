package graph

import (
	"maps"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/instance"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// canonicalizerSchema declares one type whose key canonicalizes and one whose key does not, so the
// canonicalizer is active for both.
func canonicalizerSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "canon"

type Plain {
	id String primary
}

type Stamped {
	observed_at Timestamp primary
}
`, "canon.yammm")
	if err != nil {
		t.Fatalf("schema: %s", err)
	}
	return s
}

func TestCanonicalizerKey_AllocatesNothingForAPlainKey(t *testing.T) {
	s := canonicalizerSchema(t)
	plain, _ := s.Type("Plain")
	c := newCanonicalizer(s)
	k := immutable.WrapKey([]any{"x"})
	c.key(plain.ID(), k)
	if allocs := testing.AllocsPerRun(100, func() { c.key(plain.ID(), k) }); allocs != 0 {
		t.Errorf("key allocates %v per call on a type whose key does not canonicalize; want 0", allocs)
	}
}

func TestCanonicalizerKey_MemoisesPerType(t *testing.T) {
	s := canonicalizerSchema(t)
	stamped, _ := s.Type("Stamped")
	plain, _ := s.Type("Plain")
	c := newCanonicalizer(s)

	if got := c.key(stamped.ID(), immutable.WrapKey([]any{"2020-01-02T03:04:05+00:00"})).String(); got != `["2020-01-02T03:04:05Z"]` {
		t.Fatalf("canonical key = %s", got)
	}
	positions, ok := c.byKeyType[stamped.ID()]
	if !ok || len(positions) != 1 || positions[0].index != 0 {
		t.Errorf("byKeyType[Stamped] = %v, %v; want one position at index 0", positions, ok)
	}
	c.key(plain.ID(), immutable.WrapKey([]any{"x"}))
	if positions, ok := c.byKeyType[plain.ID()]; !ok || len(positions) != 0 {
		t.Errorf("byKeyType[Plain] = %v, %v; want an empty entry", positions, ok)
	}
}

// A String key is returned unparsed, so [Snapshot.InstanceByKey] stays one map read.
func TestCanonicalizerAddress_PlainKeyAllocatesNothing(t *testing.T) {
	s := canonicalizerSchema(t)
	plain, _ := s.Type("Plain")
	stamped, _ := s.Type("Stamped")
	c := newCanonicalizer(s)
	if allocs := testing.AllocsPerRun(100, func() { c.address(plain.ID(), `["x"]`) }); allocs != 0 {
		t.Errorf("address allocates %v per call on a type whose key does not canonicalize; want 0", allocs)
	}
	if got := c.address(stamped.ID(), `["2020-01-02T03:04:05+00:00"]`); got != `["2020-01-02T03:04:05Z"]` {
		t.Errorf("address on a Timestamp key = %s, want the canonical rendering", got)
	}
	if got := c.address(stamped.ID(), "not an address"); got != "not an address" {
		t.Errorf("address on a string ParseKey refuses = %q, want it as spelled", got)
	}
}

// A lookup canonicalizes its address, so only the index shows how the key is stored.
func TestAdd_IndexKeyIsTheCanonicalKey(t *testing.T) {
	s := canonicalizerSchema(t)
	stamped, _ := s.Type("Stamped")
	const raw, canonical = "2020-01-02T03:04:05+00:00", `["2020-01-02T03:04:05Z"]`
	g := New(s)
	if err := g.Add(t.Context(), instancetest.Valid(t, s, "Stamped", map[string]any{"observed_at": raw})); err != nil {
		t.Fatalf("add: %s", err)
	}
	idx := g.Snapshot().instanceIndex[stamped.ID()]
	if len(idx) != 1 {
		t.Errorf("index holds %d entries, want 1", len(idx))
	}
	if _, ok := idx[canonical]; !ok {
		t.Errorf("index keys = %v, want %s", slices.Collect(maps.Keys(idx)), canonical)
	}
}

// A loaded instance carries a source name and a zero span.
func TestCompareDuplicates_LoadedRecordsOrderBySourceName(t *testing.T) {
	id := instancetest.TypeID(t, "dup.yammm", "T")
	key := immutable.WrapKey([]any{"k"})
	conflict := newInstance("T", id, key, immutable.WrapProperties(nil), instance.Provenance{}, false)
	// graph cannot import snapshot, so the decoder's shape is built here.
	loaded := func(source string) Duplicate {
		prov := instance.NewProvenance(source, path.Root, location.Span{})
		inst := newInstance("T", id, key, immutable.WrapProperties(nil), prov, false)
		return newDuplicate(inst, conflict)
	}
	if c := compareDuplicates(nil, loaded("a.json"), loaded("b.json")); c >= 0 {
		t.Errorf("a.json against b.json = %d; want negative, ordered by source name", c)
	}
	if c := compareDuplicates(nil, loaded("a.json"), loaded("a.json")); c != 0 {
		t.Errorf("a.json against a.json = %d; want a tie within one source name", c)
	}
}
