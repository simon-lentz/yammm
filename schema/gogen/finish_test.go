package gogen

import (
	"strings"
	"testing"
)

// One imported source's key is withdrawn, so the entry's import misses it on re-load.
func TestFinish_RefusesAnEmbeddedStoreThatDoesNotReload(t *testing.T) {
	t.Parallel()

	g, err := newGenerator(loadFixture(t, "imports/main"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := g.generate()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.finish(data); err != nil {
		t.Fatalf("finish over the emitted store = %v, want nil", err)
	}
	for k := range g.embedded {
		if k != g.entryKey {
			delete(g.embedded, k)
			break
		}
	}
	if _, err := g.finish(data); err == nil || !strings.Contains(err.Error(), "does not re-load") {
		t.Errorf("finish = %v, want the store refused", err)
	}
}

// The entry's embedded text gains a type, so the store re-loads cleanly and hashes unlike the emitted
// SchemaHash.
func TestFinish_RefusesAStoreThatReloadsToAnotherSchema(t *testing.T) {
	t.Parallel()

	g, err := newGenerator(loadFixture(t, "scalars"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := g.generate()
	if err != nil {
		t.Fatal(err)
	}
	g.embedded[g.entryKey] = append(g.embedded[g.entryKey], []byte("\ntype Extra {\n\tid String primary\n}\n")...)
	if _, err := g.finish(data); err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Errorf("finish = %v, want the store refused for its hash", err)
	}
}
