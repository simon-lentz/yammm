package schema_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
)

var addrEntrySource = testdataSchema("addressable_entry")

var addrBaseSource = testdataSchema("addressable_base")

var addrDeepSource = testdataSchema("addressable_deep")

func loadAddrSchema(t *testing.T) schema.Schema {
	t.Helper()
	return loadAddrSchemaWith(t, "")
}

// loadAddrSchemaWith appends decl to each schema of the fixture. A second load's identities name the same
// schema paths as the first's.
func loadAddrSchemaWith(t *testing.T, decl string) schema.Schema {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"entry.yammm": []byte(addrEntrySource + decl),
		"base.yammm":  []byte(addrBaseSource + decl),
		"deep.yammm":  []byte(addrDeepSource + decl),
	}, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	return s
}

const noSuchType = "\ntype NoSuchType {\n\tid String primary\n}\n"

func closureTypes(s schema.Schema) []schema.Type {
	var out []schema.Type
	for member := range s.Closure() {
		out = append(out, slices.Collect(member.Types())...)
	}
	return out
}

// The closure holds all three origins and one bare name three schemas declare.
func TestAddressableTag_IsResolveTypeNameInverse(t *testing.T) {
	t.Parallel()
	s := loadAddrSchema(t)

	var accepted, refused int
	for _, typ := range closureTypes(s) {
		id := typ.ID()
		tag, ok := schema.AddressableTag(s, id)
		if !ok {
			refused++
			assert.Empty(t, tag, "%s", id)
			for _, spelling := range []string{id.Name(), "base." + id.Name(), "deep." + id.Name()} {
				got, found := s.ResolveTypeName(spelling)
				assert.False(t, found && got.ID() == id, "%s: refused, but %q resolves to it", id, spelling)
			}
			continue
		}
		accepted++
		got, found := s.ResolveTypeName(tag)
		if !assert.True(t, found, "%s: tag %q does not resolve", id, tag) {
			continue
		}
		assert.Equal(t, id, got.ID(), tag)
	}

	require.NotZero(t, accepted, "the sweep must exercise both sides")
	require.NotZero(t, refused, "the sweep must exercise both sides")
}

func TestAddressableTag_RefusesATransitivelyImportedType(t *testing.T) {
	t.Parallel()
	s := loadAddrSchema(t)

	base, ok := s.ImportByAlias("base")
	require.True(t, ok, "import alias base did not resolve")
	require.False(t, base.Schema().IsZero(), "import alias base did not resolve")
	deep, ok := base.Schema().ImportByAlias("deep")
	require.True(t, ok, "import alias deep did not resolve")
	require.False(t, deep.Schema().IsZero(), "import alias deep did not resolve")
	probe, ok := deep.Schema().Type("Probe")
	require.True(t, ok, "deep.Probe not found")

	tag, ok := schema.AddressableTag(s, probe.ID())
	assert.False(t, ok, "a transitively imported type is addressable as %q", tag)
	assert.Equal(t, "deep#Probe", schema.TagForm(s, probe.ID()))
}

// A TypeID from another load of an imported path can hold a name that schema never declared.
func TestAddressableTag_RefusesANameTheAliasedSchemaDoesNotDeclare(t *testing.T) {
	t.Parallel()
	s := loadAddrSchema(t)

	base, ok := s.ImportByAlias("base")
	require.True(t, ok, "import alias base did not resolve")
	require.False(t, base.Schema().IsZero(), "import alias base did not resolve")
	_, ok = base.Schema().Type("NoSuchType")
	require.False(t, ok, "fixture is vacuous: base declares NoSuchType")
	other := resolveImportSchema(t, loadAddrSchemaWith(t, noSuchType), "base")
	require.Equal(t, base.Schema().SourceID(), other.SourceID())

	tag, ok := schema.AddressableTag(s, schemaType(t, other, "NoSuchType").ID())
	assert.False(t, ok, "a name the aliased schema does not declare is addressable as %q", tag)
}

func TestAddressableTag_SeparatesOneNameThreeSchemasDeclare(t *testing.T) {
	t.Parallel()
	s := loadAddrSchema(t)

	local, ok := s.Type("Beacon")
	require.True(t, ok, "local Beacon not found")
	base, _ := s.ImportByAlias("base")
	imported, ok := base.Schema().Type("Beacon")
	require.True(t, ok, "base.Beacon not found")
	deepImp, _ := base.Schema().ImportByAlias("deep")
	transitive, ok := deepImp.Schema().Type("Beacon")
	require.True(t, ok, "deep.Beacon not found")

	localTag, localOK := schema.AddressableTag(s, local.ID())
	importedTag, importedOK := schema.AddressableTag(s, imported.ID())
	require.True(t, localOK, "the local Beacon was refused")
	require.True(t, importedOK, "base.Beacon was refused")
	assert.NotEqual(t, importedTag, localTag)
	_, ok = schema.AddressableTag(s, transitive.ID())
	assert.False(t, ok, "the transitively imported Beacon is addressable")
}

func TestTagForm_DenotesOneTypeWithinALoad(t *testing.T) {
	t.Parallel()
	s := loadAddrSchema(t)

	want := map[string]bool{
		"Beacon": true, "base.Basin": true, "base.Beacon": true,
		"deep#Probe": true, "deep#Beacon": true,
	}
	seen := map[string]schema.TypeID{}
	for member := range s.Closure() {
		for typ := range member.Types() {
			name := schema.TagForm(s, typ.ID())
			other, ok := seen[name]
			assert.False(t, ok, "%s and %s both render as %q", other, typ.ID(), name)
			seen[name] = typ.ID()
			assert.True(t, want[name], "%s renders as %q, not one of the expected forms", typ.ID(), name)
			if resolved, ok := s.ResolveTypeName(name); ok {
				assert.Equal(t, typ.ID(), resolved.ID(), name)
			}
		}
	}
	assert.Len(t, seen, len(want))
}

// An identity from another load can hold a name its schema does not declare.
func TestTagForm_RendersAnIdentityByItsSchemaPath(t *testing.T) {
	t.Parallel()
	s := loadAddrSchema(t)
	other := loadAddrSchemaWith(t, noSuchType)
	otherBase := resolveImportSchema(t, other, "base")

	for want, id := range map[string]schema.TypeID{
		"NoSuchType":      schemaType(t, other, "NoSuchType").ID(),
		"base.NoSuchType": schemaType(t, otherBase, "NoSuchType").ID(),
		"deep#NoSuchType": schemaType(t, resolveImportSchema(t, otherBase, "deep"), "NoSuchType").ID(),
	} {
		assert.Equal(t, want, schema.TagForm(s, id), "%s", id)
	}
}

func TestAddressableTag_AZeroSchemaAddressesNothing(t *testing.T) {
	s, err := schema.LoadString(t.Context(), mSchema, "m.yammm")
	require.NoError(t, err)
	typ, ok := s.Type("T")
	require.True(t, ok, "no type T")
	tag, ok := schema.AddressableTag(schema.Schema{}, typ.ID())
	assert.Empty(t, tag)
	assert.False(t, ok)
}
