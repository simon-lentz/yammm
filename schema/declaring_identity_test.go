package schema_test

import (
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// An inherited property's scope and an inherited relation's owner are the
// declaring type's identity, so a reader tells an imported ancestor from a
// local type of the same name.
func TestInheritance_ScopeAndOwnerAreTheDeclaringTypesIdentity(t *testing.T) {
	t.Parallel()
	s, res := loadMainAndLib(t, `abstract type Base { q String }
type T extends Base, lib.Base { id String primary }`, `type Y { id String primary }
abstract type Base {
	p String
	--> R (_:many) Y
}`)
	if s.IsZero() {
		t.Fatalf("load failed: %v", res)
	}
	tt, _ := s.Type("T")
	localBase, _ := s.Type("Base")
	libBase, ok := s.ResolveTypeName("lib.Base")
	if !ok {
		t.Fatal("lib.Base does not resolve")
	}
	p, _ := tt.Property("p")
	if got := p.DeclaringScope().TypeID(); got != libBase.ID() {
		t.Errorf("T.p is declared on %s, want %s", got, libBase.ID())
	}
	q, _ := tt.Property("q")
	if got := q.DeclaringScope().TypeID(); got != localBase.ID() {
		t.Errorf("T.q is declared on %s, want %s", got, localBase.ID())
	}
	r, ok := tt.Relation("R")
	if !ok {
		t.Fatal("T does not inherit R")
	}
	if got := r.OwnerID(); got != libBase.ID() {
		t.Errorf("R's owner is %s, want %s", got, libBase.ID())
	}
	if got := schema.TagForm(s, r.OwnerID()); got != "lib.Base" {
		t.Errorf("TagForm(R's owner) = %q, want lib.Base", got)
	}
}
