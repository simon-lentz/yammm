package schema_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// requireOK logs every collected issue before it fails, so a load failure is diagnosable.
func requireOK(t *testing.T, result diag.Result) {
	t.Helper()
	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Unexpected issue: %v", issue)
		}
	}
	assert.NoError(t, diagtest.Err(result), "Unexpected errors: %v", result)
}

func loadOK(t *testing.T, source string) schema.Schema {
	t.Helper()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), source, "test.yammm", schema.WithWarnings(warn))
	})
	requireOK(t, result)
	require.False(t, s.IsZero())
	return s
}

func loadErr(t *testing.T, source string) diag.Result {
	t.Helper()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), source, "test.yammm", schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "load should fail")
	require.Error(t, diagtest.Err(result), "load should produce error diagnostics")
	return result
}

func TestString_SimpleSchema(t *testing.T) {
	source := `schema "test" type Person { name String primary }`
	s := loadOK(t, source)
	assert.Equal(t, "test", s.Name())

	typ, ok := s.Type("Person")
	require.True(t, ok)
	assert.Equal(t, "Person", typ.Name())
}

func TestString_EmptySchema(t *testing.T) {
	source := `schema "empty"`
	s := loadOK(t, source)
	assert.Equal(t, "empty", s.Name())
}

func TestString_SyntaxError(t *testing.T) {
	source := `not a valid schema at all!!!`
	loadErr(t, source)
}

func TestString_DataTypeResolution_PreservesCase(t *testing.T) {
	source := `schema "test"

type Name = String[1, 100]
type Email = Pattern["^[^@]+@[^@]+$"]

type Person {
	id String primary
	fullName Name required
	email Email required
}`

	ctx := t.Context()
	s, err := schema.LoadString(ctx, source, "test.yammm")

	require.NoError(t, err, "result: %v", err)
	require.False(t, s.IsZero())

	nameType, ok := s.DataType("Name")
	require.True(t, ok, "should find DataType 'Name' (not 'name')")
	assert.Equal(t, "Name", nameType.Name())

	emailType, ok := s.DataType("Email")
	require.True(t, ok, "should find DataType 'Email' (not 'email')")
	assert.Equal(t, "Email", emailType.Name())

	person, ok := s.Type("Person")
	require.True(t, ok)

	fullName, ok := person.Property("fullName")
	require.True(t, ok)
	alias, ok := fullName.Constraint().(schema.AliasConstraint)
	require.True(t, ok)
	assert.Equal(t, "Name", alias.DataTypeName(), "should preserve 'Name' case")

	dt, ok := s.DataType(alias.DataTypeName())
	require.True(t, ok, "alias name should match indexed datatype")
	assert.Equal(t, nameType, dt)
}

func TestSources_SimpleSchema(t *testing.T) {
	sources := map[string][]byte{
		"main.yammm": []byte(`schema "main" type Person { name String primary }`),
	}
	ctx := t.Context()

	s, err := schema.LoadSourcesWithEntry(ctx, sources, "main.yammm", schema.WithModuleRoot("/project"))

	require.False(t, s.IsZero())
	assert.Equal(t, "main", s.Name())
	require.NoError(t, err)
}

func TestSources_EmptySources(t *testing.T) {
	sources := map[string][]byte{}
	ctx := t.Context()

	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, sources, "main.yammm", schema.WithModuleRoot("/project"), schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal())
	assert.Contains(t, result.String(), "no sources provided")
}

func TestSourcesWithEntry_ExplicitEntry(t *testing.T) {
	// An empty entry path would select beta.yammm, the first key in lexicographic order.
	sources := map[string][]byte{
		"beta.yammm":  []byte(`schema "beta" type BetaType { id String primary }`),
		"gamma.yammm": []byte(`schema "gamma" type GammaType { name String primary }`),
	}
	ctx := t.Context()

	s, err := schema.LoadSourcesWithEntry(ctx, sources, "gamma.yammm", schema.WithModuleRoot("/project"))

	require.False(t, s.IsZero())
	assert.Equal(t, "gamma", s.Name(), "should load gamma schema, not beta")
	require.NoError(t, err)

	_, ok := s.Type("GammaType")
	assert.True(t, ok, "GammaType should exist in loaded schema")
}

func TestSourcesWithEntry_FallbackToLexicographic(t *testing.T) {
	sources := map[string][]byte{
		"beta.yammm":  []byte(`schema "beta" type BetaType { id String primary }`),
		"alpha.yammm": []byte(`schema "alpha" type AlphaType { name String primary }`),
	}
	ctx := t.Context()

	s, err := schema.LoadSourcesWithEntry(ctx, sources, "", schema.WithModuleRoot("/project"))

	require.False(t, s.IsZero())
	assert.Equal(t, "alpha", s.Name(), "should load alpha schema (lexicographically first)")
	require.NoError(t, err)
}

func TestSourcesWithEntry_EntryNotInSources(t *testing.T) {
	sources := map[string][]byte{
		"main.yammm": []byte(`schema "main"`),
	}
	ctx := t.Context()

	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, sources, "nonexistent.yammm", schema.WithModuleRoot("/project"), schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal())
	assert.Contains(t, result.String(), "not found in sources")
}

func TestSourcesWithEntry_EmptySources(t *testing.T) {
	sources := map[string][]byte{}
	ctx := t.Context()

	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, sources, "main.yammm", schema.WithModuleRoot("/project"), schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal())
	assert.Contains(t, result.String(), "no sources provided")
}

func TestLoad_FileNotFound(t *testing.T) {
	ctx := t.Context()

	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, "/nonexistent/path/schema.yammm", schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal())
}

func TestLoad_NilContextPanicNamesTheCall(t *testing.T) {
	sources := map[string][]byte{"main.yammm": []byte(`schema "main"`)}
	for want, call := range map[string]func(){
		"schema.Load: nil context": func() {
			_, _ = schema.Load(nil, "/some/path.yammm") //nolint:staticcheck // intentional nil
		},
		"schema.LoadString: nil context": func() {
			_, _ = schema.LoadString(nil, `schema "test"`, "test.yammm") //nolint:staticcheck // intentional nil
		},
		"schema.LoadSourcesWithEntry: nil context": func() {
			_, _ = schema.LoadSourcesWithEntry(nil, sources, "main.yammm", schema.WithModuleRoot("/project")) //nolint:staticcheck // intentional nil
		},
	} {
		assert.PanicsWithValue(t, want, call)
	}
}

func TestLoad_RealFile(t *testing.T) {
	tmpDir := t.TempDir()
	schemaPath := filepath.Join(tmpDir, "test.yammm")
	content := `schema "test" type User { id String primary }`
	err := os.WriteFile(schemaPath, []byte(content), 0o600)
	require.NoError(t, err)

	ctx := t.Context()
	s, result := schema.Load(ctx, schemaPath)

	require.False(t, s.IsZero())
	assert.Equal(t, "test", s.Name())
	require.NoError(t, result)

	typ, ok := s.Type("User")
	require.True(t, ok)
	assert.Equal(t, "User", typ.Name())
}

func TestLoad_WithImport(t *testing.T) {
	tmpDir := t.TempDir()

	commonPath := filepath.Join(tmpDir, "common.yammm")
	commonContent := `schema "common" type Base { id String primary }`
	err := os.WriteFile(commonPath, []byte(commonContent), 0o600)
	require.NoError(t, err)

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./common" type User extends common.Base { name String }`
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err)

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	assert.Equal(t, "main", s.Name())
	require.NoError(t, diagtest.Err(result), "Unexpected errors: %v", result)

	typ, ok := s.Type("User")
	require.True(t, ok)
	assert.Equal(t, "User", typ.Name())
}

func TestLoad_ImportCycle(t *testing.T) {
	tmpDir := t.TempDir()

	aPath := filepath.Join(tmpDir, "a.yammm")
	aContent := `schema "a" import "./b"`
	err := os.WriteFile(aPath, []byte(aContent), 0o600)
	require.NoError(t, err)

	bPath := filepath.Join(tmpDir, "b.yammm")
	bContent := `schema "b" import "./a"`
	err = os.WriteFile(bPath, []byte(bContent), 0o600)
	require.NoError(t, err)

	ctx := t.Context()
	s, result := schema.Load(ctx, aPath, schema.WithModuleRoot(tmpDir))

	assert.True(t, s.IsZero())
	require.Error(t, result)
}

func TestLoad_DuplicateImport(t *testing.T) {
	tmpDir := t.TempDir()

	commonPath := filepath.Join(tmpDir, "common.yammm")
	commonContent := `schema "common" type Base { id String }`
	err := os.WriteFile(commonPath, []byte(commonContent), 0o600)
	require.NoError(t, err)

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./common" import "./common"`
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err)

	ctx := t.Context()
	s, result := schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir))

	assert.True(t, s.IsZero())
	require.Error(t, result)
}

func TestLoad_ReservedKeywordAlias(t *testing.T) {
	tmpDir := t.TempDir()

	otherPath := filepath.Join(tmpDir, "other.yammm")
	err := os.WriteFile(otherPath, []byte(`schema "other"`), 0o600)
	require.NoError(t, err)

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./other" as type`
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err)

	ctx := t.Context()
	s, result := schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir))

	assert.True(t, s.IsZero())
	require.Error(t, result)
}

func TestLoad_PathEscape(t *testing.T) {
	tmpDir := t.TempDir()
	moduleRoot := filepath.Join(tmpDir, "project")
	require.NoError(t, os.Mkdir(moduleRoot, 0o750))

	outsidePath := filepath.Join(tmpDir, "escaped.yammm")
	escapedContent := `schema "escaped"`
	require.NoError(t, os.WriteFile(outsidePath, []byte(escapedContent), 0o600))

	mainPath := filepath.Join(moduleRoot, "main.yammm")
	mainContent := `schema "main" import "../escaped"`
	err := os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err)

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagtest.Err(result))

	found := false
	for _, issue := range slices.Collect(result.Issues()) {
		if strings.Contains(issue.Message(), "escapes the module root") {
			found = true
			break
		}
	}
	assert.True(t, found, "Expected path escape error, got: %v", result)
}

func TestLoad_SymlinkCanonicalization(t *testing.T) {
	tmpDir := t.TempDir()
	subDir := filepath.Join(tmpDir, "subdir")
	require.NoError(t, os.Mkdir(subDir, 0o750))

	schemaPath := filepath.Join(subDir, "test.yammm")
	content := `schema "test" type Person { name String primary }`
	require.NoError(t, os.WriteFile(schemaPath, []byte(content), 0o600))

	linkPath := filepath.Join(tmpDir, "link.yammm")
	if err := os.Symlink(schemaPath, linkPath); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}

	ctx := t.Context()

	s1, result1 := schema.Load(ctx, linkPath)
	require.False(t, s1.IsZero())
	require.NoError(t, result1)

	s2, result2 := schema.Load(ctx, schemaPath)
	require.False(t, s2.IsZero())
	require.NoError(t, result2)

	assert.Equal(t, s1.SourceID(), s2.SourceID(), "Symlink and direct path should resolve to same SourceID")
}

func TestString_InvariantExpression(t *testing.T) {
	source := `schema "test"

type Item {
	id String primary
	quantity Integer
	! "Quantity must be non-negative" quantity >= 0
}`
	ctx := t.Context()

	s, err := schema.LoadString(ctx, source, "test.yammm")

	require.False(t, s.IsZero())
	require.NoError(t, err, "Unexpected errors: %v", err)

	itemType, ok := s.Type("Item")
	require.True(t, ok)

	invs := slices.Collect(itemType.Invariants())
	require.Len(t, invs, 1)

	e := expr.InvariantExpression(invs[0])
	require.NotNil(t, e, "invariant expression should survive load pipeline")

	sexpr, ok := e.(expr.SExpr)
	require.True(t, ok, "the expression is %T; want an expr.SExpr", e)
	assert.Equal(t, ">=", sexpr.Op(), "expression should be a >= comparison")
}

func TestString_RelationTargetIDResolved(t *testing.T) {
	source := `schema "test"

type Target { id String primary }

type Owner {
	id String primary
	--> REL Target
}`
	ctx := t.Context()

	s, err := schema.LoadString(ctx, source, "test.yammm")

	require.False(t, s.IsZero())
	require.NoError(t, err, "Unexpected errors: %v", err)

	ownerType, ok := s.Type("Owner")
	require.True(t, ok)

	assocs := slices.Collect(ownerType.Associations())
	require.Len(t, assocs, 1)

	rel := assocs[0]
	assert.False(t, rel.TargetID().IsZero(), "relation targetID should be resolved")
	assert.Equal(t, "Target", rel.TargetID().Name())
	assert.Equal(t, s.SourceID(), rel.TargetID().SchemaPath())
}

func TestString_CompositionTargetIDResolved(t *testing.T) {
	source := `schema "test"

part type Component { id String }

type Container {
	id String primary
	*-> PARTS Component
}`
	ctx := t.Context()

	s, err := schema.LoadString(ctx, source, "test.yammm")

	require.False(t, s.IsZero())
	require.NoError(t, err, "Unexpected errors: %v", err)

	containerType, ok := s.Type("Container")
	require.True(t, ok)

	comps := slices.Collect(containerType.Compositions())
	require.Len(t, comps, 1)

	rel := comps[0]
	assert.False(t, rel.TargetID().IsZero(), "composition targetID should be resolved")
	assert.Equal(t, "Component", rel.TargetID().Name())
	assert.Equal(t, s.SourceID(), rel.TargetID().SchemaPath())
}

func TestLoad_CrossSchemaRelationTargetID(t *testing.T) {
	tmpDir := t.TempDir()

	targetPath := filepath.Join(tmpDir, "target.yammm")
	targetContent := `schema "target" type Entity { id String primary }`
	require.NoError(t, os.WriteFile(targetPath, []byte(targetContent), 0o600))

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main"
import "./target" as t
type Owner { id String primary --> REL t.Entity }`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagtest.Err(result), "Unexpected errors: %v", result)

	ownerType, ok := s.Type("Owner")
	require.True(t, ok)

	assocs := slices.Collect(ownerType.Associations())
	require.Len(t, assocs, 1)

	rel := assocs[0]
	assert.False(t, rel.TargetID().IsZero(), "relation targetID should be resolved")
	assert.Equal(t, "Entity", rel.TargetID().Name())

	assert.NotEqual(t, s.SourceID(), rel.TargetID().SchemaPath(), "targetID should point to imported schema")
}

func TestLoad_CrossSchemaCompositionTargetID(t *testing.T) {
	tmpDir := t.TempDir()

	componentPath := filepath.Join(tmpDir, "component.yammm")
	componentContent := `schema "component" part type Widget { id String }`
	require.NoError(t, os.WriteFile(componentPath, []byte(componentContent), 0o600))

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main"
import "./component" as c
type Container { id String primary *-> WIDGETS c.Widget }`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagtest.Err(result), "Unexpected errors: %v", result)

	containerType, ok := s.Type("Container")
	require.True(t, ok)

	comps := slices.Collect(containerType.Compositions())
	require.Len(t, comps, 1)

	rel := comps[0]
	assert.False(t, rel.TargetID().IsZero(), "composition targetID should be resolved")
	assert.Equal(t, "Widget", rel.TargetID().Name())

	assert.NotEqual(t, s.SourceID(), rel.TargetID().SchemaPath(), "targetID should point to imported schema")
}

// The error is a validation error and not a parse error, so the rule is held through the completion phase.
func TestString_SchemaNilWhenErrorsExist(t *testing.T) {
	source := `schema "test"
type Person {
	name String
	--> FRIEND NonExistentType
}`
	ctx := t.Context()

	s, err := schema.LoadString(ctx, source, "test.yammm")

	require.Error(t, err, "should have validation errors for undefined type")
	require.True(t, s.IsZero(), "the schema must be zero beside an error")
}

// A loadingSchemas marker that outlives the failed load would draw a false import cycle.
func TestSources_RecoveryAfterParseFailure(t *testing.T) {
	ctx := t.Context()
	tmpDir := t.TempDir()

	brokenSources := map[string][]byte{
		"main.yammm": []byte(`schema "main"
type Person {
	INVALID SYNTAX HERE
}`),
	}

	s1, err := schema.LoadSourcesWithEntry(ctx, brokenSources, "main.yammm", schema.WithModuleRoot(tmpDir))
	require.Error(t, err, "should have parse errors")
	require.True(t, s1.IsZero(), "schema should be nil on errors")

	// A marker left by the first load would fail this one with a false import cycle.
	fixedSources := map[string][]byte{
		"main.yammm": []byte(`schema "main"
type Person {
	name String primary
}`),
	}

	s2, err := schema.LoadSourcesWithEntry(ctx, fixedSources, "main.yammm", schema.WithModuleRoot(tmpDir))
	require.NoError(t, err, "fixed schema should have no errors: %v", err)
	require.False(t, s2.IsZero(), "fixed schema should load successfully")
}

func TestLoad_CrossSchemaInheritance_AllProperties(t *testing.T) {
	tmpDir := t.TempDir()

	basePath := filepath.Join(tmpDir, "base.yammm")
	baseContent := `schema "base"
type Base {
	id String primary
	name String
}`
	require.NoError(t, os.WriteFile(basePath, []byte(baseContent), 0o600))

	derivedPath := filepath.Join(tmpDir, "derived.yammm")
	derivedContent := `schema "derived"
import "./base" as b
type Child extends b.Base {
	age Integer
}`
	require.NoError(t, os.WriteFile(derivedPath, []byte(derivedContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, derivedPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagtest.Err(result))

	child, ok := s.Type("Child")
	require.True(t, ok)

	allProps := slices.Collect(child.AllProperties())
	propNames := make([]string, len(allProps))
	for i, p := range allProps {
		propNames[i] = p.Name()
	}

	assert.Contains(t, propNames, "id", "should inherit 'id' from Base")
	assert.Contains(t, propNames, "name", "should inherit 'name' from Base")
	assert.Contains(t, propNames, "age", "should have own 'age' property")
	assert.Len(t, allProps, 3, "should have exactly 3 properties (2 inherited + 1 own)")

	props := slices.Collect(child.Properties())
	assert.Len(t, props, 1, "should have 1 own property")
	assert.Equal(t, "age", props[0].Name())

	superTypes := slices.Collect(child.SuperTypes())
	require.Len(t, superTypes, 1)
	assert.Equal(t, "Base", superTypes[0].Name())
}

// The markers of both the main schema and its import must be cleared.
func TestSources_RecoveryAfterImportFailure(t *testing.T) {
	ctx := t.Context()
	tmpDir := t.TempDir()

	brokenSources := map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./helper"
type Person {
	name String primary
}`),
		"helper.yammm": []byte(`INVALID`),
	}

	s1, err := schema.LoadSourcesWithEntry(ctx, brokenSources, "main.yammm", schema.WithModuleRoot(tmpDir))
	require.Error(t, err)
	require.True(t, s1.IsZero())

	fixedSources := map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./helper"
type Person {
	name String primary
}`),
		"helper.yammm": []byte(`schema "helper"
type Base {
	id UUID primary
}`),
	}

	s2, err := schema.LoadSourcesWithEntry(ctx, fixedSources, "main.yammm", schema.WithModuleRoot(tmpDir))
	require.NoError(t, err, "should not report false import cycle: %v", err)
	require.False(t, s2.IsZero())
}

func TestLoad_MultiImportSameLevel(t *testing.T) {
	tmpDir := t.TempDir()

	bPath := filepath.Join(tmpDir, "b.yammm")
	bContent := `schema "b" type Entity { id String primary }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	cPath := filepath.Join(tmpDir, "c.yammm")
	cContent := `schema "c" type Other { name String primary }`
	require.NoError(t, os.WriteFile(cPath, []byte(cContent), 0o600))

	aPath := filepath.Join(tmpDir, "a.yammm")
	aContent := `schema "a"
import "./b" as b
import "./c" as c
type Connector {
	id String primary
	--> TO_B b.Entity
	--> TO_C c.Other
}`
	require.NoError(t, os.WriteFile(aPath, []byte(aContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagtest.Err(result), "Unexpected errors: %v", result)

	conn, ok := s.Type("Connector")
	require.True(t, ok)

	assocs := slices.Collect(conn.Associations())
	require.Len(t, assocs, 2)

	for _, rel := range assocs {
		assert.False(t, rel.TargetID().IsZero(),
			"relation %s targetID should be resolved", rel.Name())
	}

	imports := slices.Collect(s.Imports())
	require.Len(t, imports, 2, "should have 2 imports")

	aliases := make([]string, len(imports))
	for i, imp := range imports {
		aliases[i] = imp.Alias()
	}
	assert.Contains(t, aliases, "b")
	assert.Contains(t, aliases, "c")
}

func TestLoad_NestedImports(t *testing.T) {
	tmpDir := t.TempDir()

	dPath := filepath.Join(tmpDir, "d.yammm")
	dContent := `schema "d" type Deep { id String primary }`
	require.NoError(t, os.WriteFile(dPath, []byte(dContent), 0o600))

	bPath := filepath.Join(tmpDir, "b.yammm")
	bContent := `schema "b"
import "./d" as d
type Middle extends d.Deep { name String }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	aPath := filepath.Join(tmpDir, "a.yammm")
	aContent := `schema "a"
import "./b" as b
type Top extends b.Middle { age Integer }`
	require.NoError(t, os.WriteFile(aPath, []byte(aContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagtest.Err(result), "Unexpected errors: %v", result)

	// d is b's transitive dependency.
	imports := slices.Collect(s.Imports())
	require.Len(t, imports, 1, "A should only have 1 import (b), not transitive (d)")
	assert.Equal(t, "b", imports[0].Alias())

	top, ok := s.Type("Top")
	require.True(t, ok)

	allProps := slices.Collect(top.AllProperties())
	propNames := make([]string, len(allProps))
	for i, p := range allProps {
		propNames[i] = p.Name()
	}
	assert.Contains(t, propNames, "id", "should inherit 'id' from Deep via Middle")
	assert.Contains(t, propNames, "name", "should inherit 'name' from Middle")
	assert.Contains(t, propNames, "age", "should have own 'age' property")
}

func TestLoad_DiamondImportPattern(t *testing.T) {
	tmpDir := t.TempDir()

	dPath := filepath.Join(tmpDir, "d.yammm")
	dContent := `schema "d" type Shared { id String primary }`
	require.NoError(t, os.WriteFile(dPath, []byte(dContent), 0o600))

	bPath := filepath.Join(tmpDir, "b.yammm")
	bContent := `schema "b"
import "./d" as d
type BType extends d.Shared { bProp String }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	cPath := filepath.Join(tmpDir, "c.yammm")
	cContent := `schema "c"
import "./d" as d
type CType extends d.Shared { cProp String }`
	require.NoError(t, os.WriteFile(cPath, []byte(cContent), 0o600))

	aPath := filepath.Join(tmpDir, "a.yammm")
	aContent := `schema "a"
import "./b" as b
import "./c" as c
type AType {
	id String primary
	--> TO_B b.BType
	--> TO_C c.CType
}`
	require.NoError(t, os.WriteFile(aPath, []byte(aContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagtest.Err(result), "Unexpected errors: %v", result)

	atype, ok := s.Type("AType")
	require.True(t, ok)

	assocs := slices.Collect(atype.Associations())
	require.Len(t, assocs, 2)

	for _, rel := range assocs {
		assert.False(t, rel.TargetID().IsZero(),
			"relation %s targetID should be resolved", rel.Name())
	}

	imports := slices.Collect(s.Imports())
	require.Len(t, imports, 2, "A should have 2 imports (b and c)")
}

func TestLoad_PathEscape_MultiLevel(t *testing.T) {
	tmpDir := t.TempDir()
	moduleRoot := filepath.Join(tmpDir, "project")
	subdir := filepath.Join(moduleRoot, "subdir")
	require.NoError(t, os.MkdirAll(subdir, 0o750))

	outsidePath := filepath.Join(tmpDir, "escaped.yammm")
	require.NoError(t, os.WriteFile(outsidePath, []byte(`schema "escaped"`), 0o600))

	mainPath := filepath.Join(subdir, "main.yammm")
	mainContent := `schema "main" import "../../escaped"`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagtest.Err(result))

	found := false
	for _, issue := range slices.Collect(result.Issues()) {
		if strings.Contains(issue.Message(), "escapes the module root") {
			found = true
			break
		}
	}
	assert.True(t, found, "Expected path escape error for multi-level escape, got: %v", result)
}

func TestLoad_SymlinkEscape(t *testing.T) {
	tmpDir := t.TempDir()
	moduleRoot := filepath.Join(tmpDir, "project")
	require.NoError(t, os.Mkdir(moduleRoot, 0o750))

	outsideDir := filepath.Join(tmpDir, "outside")
	require.NoError(t, os.Mkdir(outsideDir, 0o750))

	targetPath := filepath.Join(outsideDir, "secret.yammm")
	require.NoError(t, os.WriteFile(targetPath, []byte(`schema "secret"`), 0o600))

	symlinkPath := filepath.Join(moduleRoot, "link.yammm")
	if err := os.Symlink(targetPath, symlinkPath); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}

	mainPath := filepath.Join(moduleRoot, "main.yammm")
	mainContent := `schema "main" import "./link"`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagtest.Err(result))

	requireLinkRefusal(t, result, "./link")
}

// linkRefusal is the reason E_PATH_ESCAPE names when a symbolic link with an absolute target refuses the
// import.
const linkRefusal = "a symbolic link on the path is absolute"

// No wider root takes an absolute link, so the message must offer none.
func requireLinkRefusal(t *testing.T, result diag.Result, importPath string) {
	t.Helper()
	requireOneEscape(t, result, importPath, linkRefusal, false)
}

func requireOneEscape(t *testing.T, result diag.Result, importPath, reason string, widen bool) {
	t.Helper()
	var got []string
	found := 0
	for issue := range result.Issues() {
		got = append(got, issue.Code().String()+": "+issue.Message())
		if issue.Code() == diag.E_PATH_ESCAPE && strings.Contains(issue.Message(), strconv.Quote(importPath)+" is refused: "+reason+";") &&
			strings.Contains(issue.Message(), "would widen") == widen {
			found++
		}
	}
	if found != 1 || len(got) != 1 {
		t.Errorf("want one E_PATH_ESCAPE for %q naming %q, widening %v; got %q", importPath, reason, widen, got)
	}
}

// A wider root follows a relative link when it holds the link's target, so the message offers one. A link
// with an absolute target is refused under every root, so its message offers none.
func TestLoad_ALinkIsRefusedByWhereItsTargetLies(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "root")
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, "outside"), 0o750))
	require.NoError(t, os.MkdirAll(root, 0o750))
	dep := filepath.Join(tmp, "outside", "dep.yammm")
	require.NoError(t, os.WriteFile(dep, []byte(`schema "dep"`), 0o600))
	if err := os.Symlink(filepath.Join("..", "outside", "dep.yammm"), filepath.Join(root, "out.yammm")); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}
	require.NoError(t, os.Symlink(dep, filepath.Join(root, "abs.yammm")))
	require.NoError(t, os.Symlink("abs.yammm", filepath.Join(root, "chain.yammm")))

	outward := "a symbolic link on the path leads outside the module root"
	tests := []struct {
		importPath, reason string
		widen              bool
	}{
		{"./out", outward, true},
		{"./chain", linkRefusal, false},
		{"./abs", linkRefusal, false},
	}
	for _, tt := range tests {
		t.Run(tt.importPath, func(t *testing.T) {
			entry := filepath.Join(root, "main.yammm")
			require.NoError(t, os.WriteFile(entry, []byte(`schema "main" import "`+tt.importPath+`"`), 0o600))
			_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			requireOneEscape(t, result, tt.importPath, tt.reason, tt.widen)
		})
	}

	wide := filepath.Join(root, "main.yammm")
	require.NoError(t, os.WriteFile(wide, []byte(`schema "main" import "./out"`), 0o600))
	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), wide, schema.WithModuleRoot(tmp), schema.WithWarnings(warn))
	})
	require.NoError(t, diagtest.Err(result), "the wider root the message offers takes the outward link")
}

// A dot-dot element in a link's target leaves the directory a link on the way led to, not the one the
// import's text names. The walk goes on past the root, so an outward link that reaches an absolute one is
// refused as absolute.
func TestLoad_ALinkIsJudgedOnTheWalkTheRootTakes(t *testing.T) {
	tmp := t.TempDir()
	dep := filepath.Join(tmp, "outside", "dep.yammm")
	require.NoError(t, os.MkdirAll(filepath.Dir(dep), 0o750))
	require.NoError(t, os.WriteFile(dep, []byte(`schema "dep"`), 0o600))
	link := func(target, name string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o750))
		if err := os.Symlink(target, name); err != nil {
			t.Skip("symlinks not supported: " + err.Error())
		}
	}
	// In each root d leads to s/t, and s/t/l.yammm to ../q.yammm, which the walk reads as s/q.yammm and the
	// import's text as q.yammm.
	walked := func(name string) string {
		root := filepath.Join(tmp, name)
		require.NoError(t, os.MkdirAll(filepath.Join(root, "s", "t"), 0o750))
		link(filepath.Join("s", "t"), filepath.Join(root, "d"))
		link(filepath.Join("..", "q.yammm"), filepath.Join(root, "s", "t", "l.yammm"))
		return root
	}
	absolute := walked("absolute")
	link(dep, filepath.Join(absolute, "s", "q.yammm"))
	link(filepath.Join("..", "outside", "dep.yammm"), filepath.Join(absolute, "q.yammm"))
	outward := walked("outward")
	link(filepath.Join("..", "..", "outside", "dep.yammm"), filepath.Join(outward, "s", "q.yammm"))
	link(dep, filepath.Join(outward, "q.yammm"))
	beyond := filepath.Join(tmp, "w", "r")
	link(filepath.Join("..", "o", "x.yammm"), filepath.Join(beyond, "l.yammm"))
	link(dep, filepath.Join(tmp, "w", "o", "x.yammm"))

	load := func(t *testing.T, root, importPath string, opts ...schema.Option) diag.Result {
		t.Helper()
		entry := filepath.Join(root, "main.yammm")
		require.NoError(t, os.WriteFile(entry, []byte(`schema "main" import "`+importPath+`"`), 0o600))
		_, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, append(opts, schema.WithWarnings(warn))...)
		})
		return result
	}
	t.Run("an absolute link the walk reaches", func(t *testing.T) {
		requireOneEscape(t, load(t, absolute, "./d/l"), "./d/l", linkRefusal, false)
	})
	t.Run("an outward link the walk reaches", func(t *testing.T) {
		requireOneEscape(t, load(t, outward, "./d/l"), "./d/l", "a symbolic link on the path leads outside the module root", true)
		require.NoError(t, diagtest.Err(load(t, outward, "./d/l", schema.WithModuleRoot(tmp))), "the wider root the message offers takes the walk")
	})
	t.Run("an absolute link beyond an outward one", func(t *testing.T) {
		requireOneEscape(t, load(t, beyond, "./l"), "./l", linkRefusal, false)
	})
	// The root opens l/../x cleaned, as x, so the walk never meets l.
	cleaned := filepath.Join(tmp, "cleaned")
	link(filepath.Join("..", "elsewhere"), filepath.Join(cleaned, "l"))
	link(dep, filepath.Join(cleaned, "x.yammm"))
	t.Run("a path the root opens cleaned", func(t *testing.T) {
		requireOneEscape(t, load(t, cleaned, "l/../x"), "l/../x", linkRefusal, false)
	})
	// A chain of n links whose first leads out of its root: l.yammm to ../cN/h1.yammm, each hK.yammm to the
	// next, the last to a file.
	chain := func(n int) string {
		root := filepath.Join(tmp, "chain"+strconv.Itoa(n))
		hops := filepath.Join(tmp, "c"+strconv.Itoa(n))
		require.NoError(t, os.MkdirAll(hops, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(hops, "real.yammm"), []byte(`schema "dep"`), 0o600))
		link(filepath.Join("..", "c"+strconv.Itoa(n), "h1.yammm"), filepath.Join(root, "l.yammm"))
		for k := 1; k < n; k++ {
			next := "h" + strconv.Itoa(k+1) + ".yammm"
			if k == n-1 {
				next = "real.yammm"
			}
			link(next, filepath.Join(hops, "h"+strconv.Itoa(k)+".yammm"))
		}
		return root
	}
	t.Run("an outward chain as long as a root follows", func(t *testing.T) {
		root := chain(8)
		requireOneEscape(t, load(t, root, "./l"), "./l", "a symbolic link on the path leads outside the module root", true)
		require.NoError(t, diagtest.Err(load(t, root, "./l", schema.WithModuleRoot(tmp))), "the wider root the message offers takes the chain")
	})
	t.Run("an outward chain longer than a root follows", func(t *testing.T) {
		root := chain(9)
		requireOneEscape(t, load(t, root, "./l"), "./l", "the path meets more than 8 symbolic links, the most a module root follows", false)
		require.Error(t, diagtest.Err(load(t, root, "./l", schema.WithModuleRoot(tmp))), "no root takes a chain past os.Root's link limit")
	})
	// Links l1.yammm to ln.yammm under a new root, each to the next and the last to last; real.yammm is a file
	// under it.
	links := func(name string, n int, last string) string {
		root := filepath.Join(tmp, name)
		require.NoError(t, os.MkdirAll(root, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(root, "real.yammm"), []byte(`schema "dep"`), 0o600))
		for k := 1; k < n; k++ {
			link("l"+strconv.Itoa(k+1)+".yammm", filepath.Join(root, "l"+strconv.Itoa(k)+".yammm"))
		}
		link(last, filepath.Join(root, "l"+strconv.Itoa(n)+".yammm"))
		return root
	}
	tooMany := "the path meets more than 8 symbolic links, the most a module root follows"
	outside := filepath.Join("..", "outside", "dep.yammm")
	t.Run("a ninth link that leads out", func(t *testing.T) {
		requireOneEscape(t, load(t, links("ninthout", 9, outside), "./l1"), "./l1", tooMany, false)
	})
	t.Run("a tenth link that leads out", func(t *testing.T) {
		requireOneEscape(t, load(t, links("tenthout", 10, outside), "./l1"), "./l1", tooMany, false)
	})
	t.Run("an absolute ninth link to a file outside", func(t *testing.T) {
		requireOneEscape(t, load(t, links("ninthabsout", 9, dep), "./l1"), "./l1", tooMany, false)
	})
	t.Run("an absolute ninth link to a file under the root", func(t *testing.T) {
		root := filepath.Join(tmp, "ninthabsin")
		requireReadFailure(t, load(t, links("ninthabsin", 9, filepath.Join(root, "real.yammm")), "./l1"))
	})
	t.Run("nine links under the root", func(t *testing.T) {
		requireReadFailure(t, load(t, links("ninthin", 9, "real.yammm"), "./l1"))
	})
	t.Run("a cycle of links under the root", func(t *testing.T) {
		requireReadFailure(t, load(t, links("cycle", 2, "l1.yammm"), "./l1"))
	})
}

// requireReadFailure requires one Fatal E_LOAD_IO_FAILURE and no E_PATH_ESCAPE.
func requireReadFailure(t *testing.T, result diag.Result) {
	t.Helper()
	var got []string
	failures := 0
	for issue := range result.Issues() {
		got = append(got, issue.Code().String()+": "+issue.Message())
		switch issue.Code() {
		case diag.E_LOAD_IO_FAILURE:
			if issue.Severity() == diag.Fatal {
				failures++
			}
		case diag.E_PATH_ESCAPE:
			failures = -1
		}
	}
	if failures != 1 {
		t.Errorf("want one Fatal E_LOAD_IO_FAILURE and no E_PATH_ESCAPE; got %q", got)
	}
}

func TestLoad_BoundaryPath_AtRoot(t *testing.T) {
	tmpDir := t.TempDir()

	helperPath := filepath.Join(tmpDir, "helper.yammm")
	require.NoError(t, os.WriteFile(helperPath, []byte(`schema "helper" type Base { id String primary }`), 0o600))

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./helper" type User extends helper.Base { name String }`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should load: %v", result)
	require.NoError(t, diagtest.Err(result))

	user, ok := s.Type("User")
	require.True(t, ok)
	allProps := slices.Collect(user.AllProperties())
	assert.Len(t, allProps, 2) // id from Base + name from User
}

// os.Root refuses a symbolic link with an absolute target wherever it points. An entry file given to Load is
// resolved before the root opens, so a symlinked entry still loads (TestLoad_SymlinkCanonicalization).
func TestLoad_SymlinkWithinModuleRoot_Blocked(t *testing.T) {
	tmpDir := t.TempDir()
	subdir := filepath.Join(tmpDir, "subdir")
	require.NoError(t, os.Mkdir(subdir, 0o750))

	targetPath := filepath.Join(subdir, "target.yammm")
	require.NoError(t, os.WriteFile(targetPath, []byte(`schema "target" type Base { id String }`), 0o600))

	symlinkPath := filepath.Join(tmpDir, "linked.yammm")
	if err := os.Symlink(targetPath, symlinkPath); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./linked"`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero(), "an absolute link loaded")
	requireLinkRefusal(t, result, "./linked")

	defaulted, defaultResult := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithWarnings(warn))
	})
	assert.True(t, defaulted.IsZero(), "an absolute link loaded under the default root")
	requireLinkRefusal(t, defaultResult, "./linked")
}

func TestLoad_ARelativeLinkInsideTheRootLoads(t *testing.T) {
	tmpDir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(tmpDir, "subdir"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "subdir", "target.yammm"),
		[]byte("schema \"target\"\n\ntype Base {\n\tid String primary\n}\n"), 0o600))
	if err := os.Symlink(filepath.Join("subdir", "target.yammm"), filepath.Join(tmpDir, "linked.yammm")); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}
	mainPath := filepath.Join(tmpDir, "main.yammm")
	require.NoError(t, os.WriteFile(mainPath,
		[]byte("schema \"main\"\n\nimport \"./linked\" as t\n\ntype User extends t.Base {\n\tname String\n}\n"), 0o600))

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})
	require.False(t, s.IsZero(), "a relative link under the root was refused: %v", result)
}

// The import's text stays under the root, so the link is what os.Root refuses, and a root given explicitly
// offers no other.
func TestLoad_ARelativeLinkThatClimbsOutIsALinkRefusal(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "project")
	require.NoError(t, os.Mkdir(root, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "secret.yammm"), []byte("schema \"secret\"\n"), 0o600))
	if err := os.Symlink(filepath.Join("..", "secret.yammm"), filepath.Join(root, "link.yammm")); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}
	mainPath := filepath.Join(root, "main.yammm")
	require.NoError(t, os.WriteFile(mainPath, []byte("schema \"main\"\n\nimport \"./link\" as l\n"), 0o600))

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), mainPath, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	assert.True(t, s.IsZero(), "a link out of the root loaded")
	requireOneEscape(t, result, "./link", "a symbolic link on the path leads outside the module root", false)
}

func TestLoad_DotDotInMiddleOfPath(t *testing.T) {
	tmpDir := t.TempDir()
	subdir := filepath.Join(tmpDir, "subdir")
	require.NoError(t, os.Mkdir(subdir, 0o750))

	helperPath := filepath.Join(tmpDir, "helper.yammm")
	require.NoError(t, os.WriteFile(helperPath, []byte(`schema "helper" type Base { id String primary }`), 0o600))

	mainPath := filepath.Join(subdir, "main.yammm")
	mainContent := `schema "main" import "../helper" type User extends helper.Base { name String }`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Relative import staying within root should work: %v", result)
	assert.NoError(t, diagtest.Err(result))
}

func TestString_CancellationReturnsError(t *testing.T) {
	source := `schema "test" type Person { name String }`

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.True(t, result.HasFatal(), "cancellation should produce fatal diagnostic")

	var foundCancelled bool
	for issue := range result.Issues() {
		assert.NotEqual(t, diag.E_INTERNAL, issue.Code(),
			"cancellation should not be reported as E_INTERNAL diagnostic")
		if issue.Code() == diag.E_CONTEXT_CANCELLED {
			foundCancelled = true
		}
	}
	assert.True(t, foundCancelled, "expected E_CONTEXT_CANCELLED diagnostic")
}

func TestString_DeadlineExceededReturnsError(t *testing.T) {
	source := `schema "test"`

	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-1*time.Second))
	defer cancel()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.True(t, result.HasFatal(), "deadline exceeded should produce fatal diagnostic")

	var foundCancelled bool
	for issue := range result.Issues() {
		if issue.Code() == diag.E_CONTEXT_CANCELLED {
			foundCancelled = true
		}
	}
	assert.True(t, foundCancelled, "expected E_CONTEXT_CANCELLED diagnostic for deadline exceeded")
}

func TestLoad_CancellationDuringImport(t *testing.T) {
	tmpDir := t.TempDir()

	aPath := filepath.Join(tmpDir, "a.yammm")
	require.NoError(t, os.WriteFile(aPath, []byte(`schema "a" import "./b.yammm"`), 0o600))

	bPath := filepath.Join(tmpDir, "b.yammm")
	require.NoError(t, os.WriteFile(bPath, []byte(`schema "b" type X { id String }`), 0o600))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.True(t, result.HasFatal(), "cancellation should produce fatal diagnostic")
}

func TestLoad_TransitiveImportsChain(t *testing.T) {
	moduleRoot := t.TempDir()

	cPath := filepath.Join(moduleRoot, "c.yammm")
	require.NoError(t, os.WriteFile(cPath, []byte(`schema "c" type BaseType { name String primary }`), 0o600))

	bPath := filepath.Join(moduleRoot, "b.yammm")
	bContent := `schema "b"
import "./c" as c
type Middle { id String primary --> BASE (one) c.BaseType }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	aPath := filepath.Join(moduleRoot, "a.yammm")
	aContent := `schema "a"
import "./b" as b
type Top { id String primary --> MIDDLE (one) b.Middle }`
	require.NoError(t, os.WriteFile(aPath, []byte(aContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	require.False(t, s.IsZero())
	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	assert.NoError(t, diagtest.Err(result))
}

func TestLoad_CycleDetection(t *testing.T) {
	moduleRoot := t.TempDir()

	aPath := filepath.Join(moduleRoot, "a.yammm")
	aContent := `schema "a"
import "./b" as b
type TypeA { ref b.TypeB }`
	require.NoError(t, os.WriteFile(aPath, []byte(aContent), 0o600))

	bPath := filepath.Join(moduleRoot, "b.yammm")
	bContent := `schema "b"
import "./a" as a
type TypeB { ref a.TypeA }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagtest.Err(result))
	hasImportCycle := false
	for _, issue := range slices.Collect(result.Issues()) {
		if strings.Contains(issue.Message(), "cycle") {
			hasImportCycle = true
			break
		}
	}
	assert.True(t, hasImportCycle, "expected import cycle error")
}

func TestLoad_NonExistentPath(t *testing.T) {
	ctx := t.Context()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, "/nonexistent/path/to/schema.yammm", schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal())
	assert.True(t, s.IsZero())
}

func TestSources_ImportBetweenSources(t *testing.T) {
	ctx := t.Context()
	moduleRoot := t.TempDir()

	basePath := filepath.Join(moduleRoot, "base.yammm")
	baseContent := []byte(`schema "base"
type BaseEntity {
	id UUID primary
	name String
}`)

	derivedPath := filepath.Join(moduleRoot, "derived.yammm")
	derivedContent := []byte(`schema "derived"
import "./base" as b
type Derived extends b.BaseEntity {
	extra String
}`)

	sources := map[string][]byte{
		basePath:    baseContent,
		derivedPath: derivedContent,
	}

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, sources, derivedPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})
	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
		t.FailNow()
	}
	require.False(t, s.IsZero())
}

func TestSources_ContextCancellation(t *testing.T) {
	moduleRoot := t.TempDir()

	mainPath := filepath.Join(moduleRoot, "main.yammm")
	mainContent := []byte(`schema "main" type Person { name String }`)

	sources := map[string][]byte{
		mainPath: mainContent,
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, sources, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal(), "cancellation should produce fatal diagnostic")
	assert.True(t, s.IsZero())
}

func TestLoad_MultipleImports(t *testing.T) {
	moduleRoot := t.TempDir()

	helper1Path := filepath.Join(moduleRoot, "helper1.yammm")
	require.NoError(t, os.WriteFile(helper1Path, []byte(`schema "helper1" type Type1 { name String primary }`), 0o600))

	helper2Path := filepath.Join(moduleRoot, "helper2.yammm")
	require.NoError(t, os.WriteFile(helper2Path, []byte(`schema "helper2" type Type2 { id String primary value Integer }`), 0o600))

	helper3Path := filepath.Join(moduleRoot, "helper3.yammm")
	require.NoError(t, os.WriteFile(helper3Path, []byte(`schema "helper3" type Type3 { id String primary flag Boolean }`), 0o600))

	mainPath := filepath.Join(moduleRoot, "main.yammm")
	mainContent := `schema "main"
import "./helper1" as h1
import "./helper2" as h2
import "./helper3" as h3
type Combined {
	id String primary
	--> REF_1 (one) h1.Type1
	--> REF_2 (one) h2.Type2
	--> REF_3 (one) h3.Type3
}`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, err := schema.Load(ctx, mainPath, schema.WithModuleRoot(moduleRoot))

	require.False(t, s.IsZero())
	require.NoError(t, err)
}

func TestString_InvalidSyntax(t *testing.T) {
	ctx := t.Context()

	source := `schema "broken"
type Entity {
	name String
	// missing closing brace`

	s, err := schema.LoadString(ctx, source, "test://broken.yammm")

	assert.True(t, s.IsZero())
	require.Error(t, err)
}

func TestString_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	source := `schema "test" type Test { name String }`
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.True(t, result.HasFatal(), "cancellation should produce fatal diagnostic")
}

func TestLoad_DiamondImport(t *testing.T) {
	moduleRoot := t.TempDir()

	dPath := filepath.Join(moduleRoot, "d.yammm")
	require.NoError(t, os.WriteFile(dPath, []byte(`schema "d" type BaseD { name String primary }`), 0o600))

	bPath := filepath.Join(moduleRoot, "b.yammm")
	require.NoError(t, os.WriteFile(bPath, []byte(`schema "b"
import "./d" as d
type TypeB { id String primary --> REF (one) d.BaseD }`), 0o600))

	cPath := filepath.Join(moduleRoot, "c.yammm")
	require.NoError(t, os.WriteFile(cPath, []byte(`schema "c"
import "./d" as d
type TypeC { id String primary --> REF (one) d.BaseD }`), 0o600))

	aPath := filepath.Join(moduleRoot, "a.yammm")
	require.NoError(t, os.WriteFile(aPath, []byte(`schema "a"
import "./b" as b
import "./c" as c
type TypeA {
	id String primary
	--> REF_B (one) b.TypeB
	--> REF_C (one) c.TypeC
}`), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	require.False(t, s.IsZero())
	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	assert.NoError(t, diagtest.Err(result))
}

func TestString_InvariantUnknownProperty(t *testing.T) {
	t.Parallel()

	source := `schema "test"

type Person {
	name String
	! "bad_check" fake_property != ""
}`
	ctx := t.Context()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	require.Error(t, diagtest.Err(result), "should have validation errors for unknown property")
	require.True(t, s.IsZero(), "the schema must be zero beside an error")

	found := false
	for _, issue := range slices.Collect(result.Issues()) {
		if issue.Code() == diag.E_UNKNOWN_PROPERTY {
			found = true
			assert.Contains(t, issue.Message(), "fake_property",
				"error message should mention the unknown property name")
		}
	}
	assert.True(t, found, "expected E_UNKNOWN_PROPERTY diagnostic")
}

func TestString_InvariantValidProperty(t *testing.T) {
	t.Parallel()

	source := `schema "test"

type Person {
	name String primary
	age Integer

	! "name_not_empty" name != ""
	! "age_positive" age >= 0
}`
	ctx := t.Context()

	s, err := schema.LoadString(ctx, source, "test.yammm")

	require.False(t, s.IsZero(), "schema should compile successfully")
	require.NoError(t, err, "unexpected errors: %v", err)

	personType, ok := s.Type("Person")
	require.True(t, ok, "Person type should exist")

	invs := slices.Collect(personType.Invariants())
	require.Len(t, invs, 2, "should have two invariants")

	for _, inv := range invs {
		require.NotNil(t, expr.InvariantExpression(inv),
			"invariant %q expression should survive load pipeline", inv.Name())
	}
}

func TestString_InvariantLambdaUnknownProperty(t *testing.T) {
	t.Parallel()

	source := `schema "test"

part type LineItem {
	quantity Integer
	price Float
}

type Order {
	id String primary

	*-> ITEMS (many) LineItem

	! "bad_field" ITEMS -> All |$item| { $item.nonexistent > 0 }
}`
	ctx := t.Context()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	require.Error(t, diagtest.Err(result), "should have validation errors for unknown property on LineItem")
	require.True(t, s.IsZero(), "the schema must be zero beside an error")

	found := false
	for _, issue := range slices.Collect(result.Issues()) {
		if issue.Code() == diag.E_UNKNOWN_PROPERTY {
			found = true
			assert.Contains(t, issue.Message(), "nonexistent",
				"error message should mention the unknown property name")
			assert.Contains(t, issue.Message(), "LineItem",
				"error message should mention the target type name")
		}
	}
	assert.True(t, found, "expected E_UNKNOWN_PROPERTY for nonexistent on LineItem")
}

// writeTwoRootsOverACommonImport writes root_a.yammm and root_b.yammm, which both import common.yammm, and
// returns their directory.
func writeTwoRootsOverACommonImport(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()

	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "common.yammm"),
		[]byte(`schema "common" type BaseCommon { id String primary }`),
		0o600,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "root_a.yammm"),
		[]byte(`schema "root_a"
import "./common" as c
type HolderA { id String primary --> REF (one) c.BaseCommon }`),
		0o600,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "root_b.yammm"),
		[]byte(`schema "root_b"
import "./common" as c
type HolderB { id String primary --> REF (one) c.BaseCommon }`),
		0o600,
	))

	return dir
}

func resolveImportSchema(t *testing.T, s schema.Schema, alias string) schema.Schema {
	t.Helper()
	imp, ok := s.ImportByAlias(alias)
	require.True(t, ok, "import alias %q not found on schema %q", alias, s.Name())
	resolved := imp.Schema()
	require.False(t, resolved.IsZero(), "import %q on schema %q has no resolved schema", alias, s.Name())
	return resolved
}

func TestLoad_EachCallCompilesItsOwnSchemas(t *testing.T) {
	dir := writeTwoRootsOverACommonImport(t)
	ctx := t.Context()

	sA, err := schema.Load(ctx, filepath.Join(dir, "root_a.yammm"),
		schema.WithModuleRoot(dir))
	require.False(t, sA.IsZero())
	require.NoError(t, err)

	sB, err := schema.Load(ctx, filepath.Join(dir, "root_b.yammm"),
		schema.WithModuleRoot(dir))
	require.False(t, sB.IsZero())
	require.NoError(t, err)

	if resolveImportSchema(t, sA, "c") == resolveImportSchema(t, sB, "c") {
		t.Error("independent Loads must produce independent Schema records for shared imports")
	}
}

// canonicalPath reads the path's spelling with [yammmtest.DiskSpelling], which shares no code with the
// loader's resolver.
func canonicalPath(t *testing.T, path string) string {
	t.Helper()
	spelled, err := yammmtest.DiskSpelling(path)
	if err != nil {
		t.Fatal(err)
	}
	return spelled
}

// rootIdentity is canonicalPath written as an identity, NFC and '/'-separated on every host: the form a
// module_root detail carries.
func rootIdentity(t *testing.T, path string) string {
	t.Helper()
	return norm.NFC.String(filepath.ToSlash(canonicalPath(t, path)))
}

// writeModuleTree writes sub/entry.yammm, which imports lib/dep.yammm by module path, and returns the root
// and the entry path.
func writeModuleTree(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "sub"), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "lib"), 0o750))
	entry := filepath.Join(root, "sub", "entry.yammm")
	require.NoError(t, os.WriteFile(entry, []byte("schema \"entry\"\n\nimport \"lib/dep\" as dep\n\ntype Thing {\n\tid String primary\n\t--> USES (one) dep.Part\n}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "lib", "dep.yammm"), []byte("schema \"dep\"\n\ntype Part {\n\tpart_id String primary\n}\n"), 0o600))
	return root, entry
}

// Imported sub-schemas record the same root as their entry.
func TestModuleRoot_Recorded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("load default is entry dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, "solo.yammm")
		require.NoError(t, os.WriteFile(path, []byte("schema \"solo\"\n\ntype T {\n\tid String primary\n}\n"), 0o600))
		// A marker in the entry file's own directory makes this assertion independent of whatever sits above
		// the temp root.
		require.NoError(t, os.WriteFile(filepath.Join(dir, moduleroot.Marker), nil, 0o600))
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(ctx, path, schema.WithWarnings(warn))
		})
		requireOK(t, res)
		assert.Equal(t, canonicalPath(t, dir), s.ModuleRoot())
	})

	t.Run("with module root, entry and import record it", func(t *testing.T) {
		t.Parallel()
		root, entry := writeModuleTree(t)
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(ctx, entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
		})
		requireOK(t, res)
		want := canonicalPath(t, root)
		assert.Equal(t, want, s.ModuleRoot())
		require.Len(t, slices.Collect(s.Imports()), 1)
		sub := slices.Collect(s.Imports())[0].Schema()
		require.False(t, sub.IsZero())
		assert.Equal(t, want, sub.ModuleRoot(), "imported sub-schema records the same root")
	})

	t.Run("load string records none", func(t *testing.T) {
		t.Parallel()
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadString(ctx, "schema \"s\"\n\ntype T {\n\tid String primary\n}\n", "inline.yammm", schema.WithWarnings(warn))
		})
		requireOK(t, res)
		assert.Empty(t, s.ModuleRoot())
	})

	t.Run("sources with entry records canonicalized dot", func(t *testing.T) {
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(ctx, map[string][]byte{
				"x.yammm": []byte("schema \"x\"\n\ntype T {\n\tid String primary\n}\n"),
			}, "x.yammm", schema.WithModuleRoot("."), schema.WithWarnings(warn))
		})
		requireOK(t, res)
		cwd, err := os.Getwd()
		require.NoError(t, err)
		assert.Equal(t, canonicalPath(t, cwd), s.ModuleRoot())
	})
}

// The message names the malformed literal itself, not a token past it.
func TestLoad_MalformedNumericLiterals(t *testing.T) {
	tests := map[string]string{
		"hex in invariant":         "schema \"t\"\n\ntype T {\n\tid String primary\n\t! \"bound\" 0x10\n}\n",
		"hex in constraint bounds": "schema \"t\"\n\ntype T {\n\tid String[0x10, 20] primary\n}\n",
		"suffixed integer":         "schema \"t\"\n\ntype T {\n\tid String primary\n\t! \"bound\" 42abc\n}\n",
	}
	for name, src := range tests {
		t.Run(name, func(t *testing.T) {
			res := loadErr(t, src)
			require.True(t, res.HasCode(diag.E_SYNTAX), "want E_SYNTAX, got: %v", diagtest.Err(res))
			assert.Contains(t, diagtest.Err(res).Error(), "malformed numeric literal")
		})
	}
}

// The exponent's sign is optional.
func TestLoad_FloatExponentForms(t *testing.T) {
	for name, bound := range map[string]string{
		"signless exponent": "2.5e10",
		"plus exponent":     "2.5e+10",
		"minus exponent":    "1.0e-5",
		"upper E":           "3.0E8",
	} {
		t.Run(name, func(t *testing.T) {
			loadOK(t, "schema \"t\"\n\ntype T {\n\tid String primary\n\tv Float[0.0, "+bound+"]\n}\n")
		})
	}
}

// diamondSources returns an import graph of 2^depth import paths and 3*depth+1 schemas: each level's two
// branch schemas import the same next-level schema.
func diamondSources(depth int) map[string][]byte {
	sources := make(map[string][]byte, 3*depth+1)
	level := func(i int) string { return fmt.Sprintf("l_%02d", i) }
	branch := func(p string, i int) string { return fmt.Sprintf("%s_%02d", p, i) }
	for i := range depth {
		sources[level(i)+".yammm"] = fmt.Appendf(nil,
			"schema %q\n\nimport %q as a\nimport %q as b\n\ntype T {\n\tid String primary\n}\n",
			level(i), branch("a", i), branch("b", i))
		for _, p := range []string{"a", "b"} {
			sources[branch(p, i)+".yammm"] = fmt.Appendf(nil,
				"schema %q\n\nimport %q as next\n\ntype T {\n\tid String primary\n}\n",
				branch(p, i), level(i+1))
		}
	}
	sources[level(depth)+".yammm"] = fmt.Appendf(nil, "schema %q\n\ntype T {\n\tid String primary\n}\n", level(depth))
	return sources
}

// Doubling the depth about doubles a load that traverses per schema, and squares one that traverses per
// import path. The assertion is that ratio, since a wall clock reports the host.
func TestLoadSources_DiamondClosureRegistrationLinear(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	load := func(depth int) time.Duration {
		sources := diamondSources(depth)
		entry := fmt.Sprintf("l_%02d.yammm", 0)
		start := time.Now()
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(ctx, sources, entry, schema.WithModuleRoot(t.TempDir()), schema.WithWarnings(warn))
		})
		elapsed := time.Since(start)
		requireOK(t, res)
		require.False(t, s.IsZero())
		return elapsed
	}

	// The floor keeps a load too fast to measure from inflating the ratio. 64 sits far above the ~2 a
	// per-schema traversal costs and far below the 2^12 a per-path one costs.
	const floor = 10 * time.Millisecond
	base := max(load(12), floor)
	doubled := load(24)

	require.Less(t, doubled, 64*base,
		"diamond closure registration must be per-schema, not per-import-path: depth 24 took %s against depth 12's %s",
		doubled, base)
}

const (
	hostPathDep   = "schema \"reldep\"\n\ntype Zone {\n\tcode String primary\n}\n"
	hostPathEntry = "schema \"relmain\"\n\nimport \"./rel_dep\" as dep\n\ntype Site {\n\tid String primary\n\t--> IN_ZONE (one) dep.Zone\n}\n"
	// hostPathDepImporting replaces hostPathDep where the import has a relative import of its own.
	hostPathDepImporting = "schema \"reldep\"\n\nimport \"./rel_leaf\" as leaf\n\ntype Zone {\n\tcode String primary\n\t--> IN_REGION (one) leaf.Region\n}\n"
	hostPathLeaf         = "schema \"relleaf\"\n\ntype Region {\n\tcode String primary\n}\n"
)

// An identity spells a decomposed name in NFC and may name no file, so every import resolves from the host
// path its importer was read from. A backslash is part of a file name on Unix.
func TestHostPath_Loads(t *testing.T) {
	t.Parallel()

	rows := []struct {
		name     string
		unixOnly bool
		run      func(t *testing.T, tmp string) (ok bool, detail string)
	}{
		{
			name: "Load, plain directory, explicit root",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "plain")
				return loadOutcome(diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), writeHostPathModule(t, dir, "rel_main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name: "Load, composed directory, explicit root",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "caf\u00e9")
				return loadOutcome(diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), writeHostPathModule(t, dir, "rel_main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name: "Load, decomposed directory, explicit root",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "cafe\u0301")
				return loadOutcome(diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), writeHostPathModule(t, dir, "rel_main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name: "Load, decomposed directory, implicit root",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "cafe\u0301")
				return loadOutcome(diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), writeHostPathModule(t, dir, "rel_main.yammm"), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name: "Load, decomposed directory, an import with a relative import of its own",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "cafe\u0301")
				entry := writeHostPathModule(t, dir, "rel_main.yammm")
				writeHostPathFile(t, filepath.Join(dir, "rel_dep.yammm"), hostPathDepImporting)
				writeHostPathFile(t, filepath.Join(dir, "rel_leaf.yammm"), hostPathLeaf)
				return loadOutcome(diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), entry, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name: "LoadSourcesWithEntry, composed directory",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				return loadSourcesOutcome(t, filepath.Join(tmp, "caf\u00e9"))
			},
		},
		{
			name: "LoadSourcesWithEntry, decomposed directory",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				return loadSourcesOutcome(t, filepath.Join(tmp, "cafe\u0301"))
			},
		},
		{
			name:     "Load, import under a directory named x\\y",
			unixOnly: true,
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, `x\y`)
				return loadOutcome(diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), writeHostPathModule(t, dir, "rel_main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name:     "Load, entry named m\\main.yammm",
			unixOnly: true,
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "e")
				return loadOutcome(diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), writeHostPathModule(t, dir, `m\main.yammm`), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name:     "a\\b.yammm and a/b.yammm are two sources",
			unixOnly: true,
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "two")
				writeHostPathFile(t, filepath.Join(dir, `a\b.yammm`), "schema \"one\"\n\ntype One {\n\tid String primary\n}\n")
				writeHostPathFile(t, filepath.Join(dir, "a", "b.yammm"), "schema \"two\"\n\ntype Two {\n\tid String primary\n}\n")
				one, resOne := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), filepath.Join(dir, `a\b.yammm`), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				})
				two, resTwo := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), filepath.Join(dir, "a", "b.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				})
				if one.IsZero() || two.IsZero() {
					return false, fmt.Sprintf("a load failed: %v / %v", issueCodes(resOne), issueCodes(resTwo))
				}
				return one.SourceID() != two.SourceID(), fmt.Sprintf("SourceIDs %q and %q", one.SourceID(), two.SourceID())
			},
		},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if row.unixOnly && runtime.GOOS == "windows" {
				t.Skip("a backslash is a separator on Windows")
			}
			ok, detail := row.run(t, t.TempDir())
			assert.True(t, ok, "the row fails: %s", detail)
		})
	}
}

// The filesystem finds one directory by two spellings, so an import resolves whichever spelling the root and
// the entry were given in.
func TestHostPath_LoadsWhenTheRootAndTheEntryAreSpelledDifferently(t *testing.T) {
	t.Parallel()

	rows := []struct {
		name string
		// spell derives the root and the entry path handed to the loader from the created directory and entry
		// path.
		spell func(dir, entry, lowerDir, lowerEntry string) (root, path string)
	}{
		{
			name:  "the root is typed in another case",
			spell: func(_, entry, lowerDir, _ string) (string, string) { return lowerDir, entry },
		},
		{
			name:  "the entry is typed in another case",
			spell: func(dir, _, _, lowerEntry string) (string, string) { return dir, lowerEntry },
		},
	}

	doors := []struct {
		name string
		load func(t *testing.T, root, path string) (schema.Schema, diag.Result)
	}{
		{
			name: "Load",
			load: func(t *testing.T, root, path string) (schema.Schema, diag.Result) {
				t.Helper()
				return diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), path, schema.WithModuleRoot(root), schema.WithWarnings(warn))
				})
			},
		},
		{
			name: "LoadSourcesWithEntry",
			load: func(t *testing.T, root, path string) (schema.Schema, diag.Result) {
				t.Helper()
				return diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{path: []byte(hostPathEntry)}, path, schema.WithModuleRoot(root), schema.WithWarnings(warn))
				})
			},
		},
	}

	for _, door := range doors {
		for _, row := range rows {
			t.Run(door.name+", "+row.name, func(t *testing.T) {
				t.Parallel()
				base := t.TempDir()
				if !yammmtest.CaseFoldingFilesystem(t, base) {
					t.Skip("the filesystem is case-sensitive, so two spellings name two directories")
				}
				dir := filepath.Join(base, "Proj")
				entry := writeHostPathModule(t, dir, "rel_main.yammm")
				lowerDir := filepath.Join(base, "proj")
				lowerEntry := filepath.Join(lowerDir, "rel_main.yammm")

				root, path := row.spell(dir, entry, lowerDir, lowerEntry)
				s, res := door.load(t, root, path)
				ok, detail := loadOutcome(s, res)
				require.True(t, ok, "loading %q under root %q fails: %s", path, root, detail)
				assert.Equal(t, canonicalPath(t, root), s.ModuleRoot(), "the root as its directory lists it")
			})
		}
	}
}

// The import is reached through a link inside the module root, so its "../" climbs out of the link's target,
// not out of the directory holding the link.
func TestHostPath_ImportThroughALinkedDirectoryResolvesFromItsTarget(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeHostPathFile(t, filepath.Join(root, "a", "b", "rel_dep.yammm"),
		"schema \"reldep\"\n\nimport \"../rel_leaf\" as leaf\n\ntype Zone {\n\tcode String primary\n\t--> IN_REGION (one) leaf.Region\n}\n")
	writeHostPathFile(t, filepath.Join(root, "a", "rel_leaf.yammm"), hostPathLeaf)
	if err := os.Symlink(filepath.Join("a", "b"), filepath.Join(root, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	entry := filepath.Join(root, "rel_main.yammm")
	writeHostPathFile(t, entry,
		"schema \"relmain\"\n\nimport \"./link/rel_dep\" as dep\n\ntype Site {\n\tid String primary\n\t--> IN_ZONE (one) dep.Zone\n}\n")

	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	loaded, detail := loadOutcome(s, res)
	require.True(t, loaded, "the load fails: %s", detail)
	dep, ok := s.ImportByAlias("dep")
	require.True(t, ok, "the entry's import dep is not bound")
	require.False(t, dep.Schema().IsZero(), "the entry's import dep is not bound")
	leaf, ok := dep.Schema().ImportByAlias("leaf")
	require.True(t, ok, "dep's import leaf is not bound")
	require.False(t, leaf.Schema().IsZero(), "dep's import leaf is not bound")
	want, err := location.SourceIDFromPath(canonicalPath(t, filepath.Join(root, "a", "rel_leaf.yammm")))
	require.NoError(t, err)
	assert.Equal(t, want, leaf.ResolvedSourceID())
}

// writeHostPathModule writes an entry that imports "./rel_dep", and the imported file, into dir, and returns
// the entry path.
func writeHostPathModule(t *testing.T, dir, entry string) string {
	t.Helper()
	writeHostPathFile(t, filepath.Join(dir, "rel_dep.yammm"), hostPathDep)
	p := filepath.Join(dir, entry)
	writeHostPathFile(t, p, hostPathEntry)
	return p
}

func writeHostPathFile(t *testing.T, p, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
}

// loadSourcesOutcome loads the entry from memory as the editor does: keyed by its resolved host path, with
// its directory as the root and the import left on disk.
func loadSourcesOutcome(t *testing.T, dir string) (bool, string) {
	t.Helper()
	entry, err := hostpath.Resolve(writeHostPathModule(t, dir, "rel_main.yammm"))
	require.NoError(t, err)
	return loadOutcome(diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(),
			map[string][]byte{entry: []byte(hostPathEntry)}, entry, schema.WithModuleRoot(filepath.Dir(entry)), schema.WithWarnings(warn))
	}))
}

func loadOutcome(s schema.Schema, res diag.Result) (bool, string) {
	return !s.IsZero() && diagtest.Err(res) == nil, fmt.Sprintf("schema loaded: %v, issues: %v", !s.IsZero(), issueCodes(res))
}

// Every span source beside the detail is an identity, not the bytes the host gives its directory.
func TestHostPath_ModuleRootDetailIsTheRootsIdentity(t *testing.T) {
	t.Parallel()

	rows := []struct{ name, dir string }{
		{"a plain root directory", "plain"},
		{"a root directory with a decomposed name", "cafe\u0301"},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), row.dir)
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, "schema \"main\"\n\nimport \"./missing\" as missing\n\ntype T {\n\tid String primary\n}\n")

			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			want := rootIdentity(t, root)

			var detail, message string
			found := false
			for issue := range res.Issues() {
				if issue.Code() != diag.E_IMPORT_RESOLVE {
					continue
				}
				found, message = true, issue.Message()
				for _, d := range issue.Details() {
					if d.Key == diag.DetailKeyModuleRoot {
						detail = d.Value
					}
				}
				break
			}
			require.True(t, found, "no E_IMPORT_RESOLVE in %v", issueCodes(res))

			assert.Equal(t, want, detail)
			assert.Contains(t, message, want)
		})
	}
}

func TestHostPath_MalformedMarkerDetailIsTheRootsIdentity(t *testing.T) {
	t.Parallel()

	rows := []struct{ name, dir string }{
		{"a plain marker directory", "plain"},
		{"a marker directory with a decomposed name", "cafe\u0301"},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), row.dir)
			writeHostPathFile(t, filepath.Join(root, moduleroot.Marker), "module example.com/thing\n")
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, "schema \"main\"\n\ntype T {\n\tid String primary\n}\n")

			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			want := rootIdentity(t, root)

			found := false
			for issue := range res.Issues() {
				if issue.Code() != diag.E_LOAD_MODULE_ROOT_MALFORMED {
					continue
				}
				found = true
				for _, d := range issue.Details() {
					if d.Key == diag.DetailKeyModuleRoot {
						assert.Equal(t, want, d.Value, "the module_root detail is the marker directory's identity")
					}
				}
			}
			require.True(t, found, "no E_LOAD_MODULE_ROOT_MALFORMED in %v", issueCodes(res))
		})
	}
}

func issueCodes(res diag.Result) []string {
	var codes []string
	for issue := range res.Issues() {
		codes = append(codes, issue.Code().String())
	}
	return codes
}

// Through a link to a descriptor, the host's name for the descriptor's file may reach no file or another one.
// So the entry is read through the path as typed, and named by it.
func TestHostPath_LoadsThroughALinkToADescriptor(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	dir := t.TempDir()
	held := filepath.Join(dir, "s.yammm")
	require.NoError(t, os.WriteFile(held, []byte(hostPathLeaf), 0o600))
	f, err := os.Open(held)
	require.NoError(t, err)
	defer f.Close()
	link := filepath.Join(dir, "l")
	require.NoError(t, os.Symlink(fmt.Sprintf("/dev/fd/%d", f.Fd()), link))
	s, err := schema.Load(t.Context(), link)
	require.NoError(t, err)
	assert.Equal(t, "relleaf", s.Name())
	want, err := location.SourceIDFromPath(link)
	require.NoError(t, err)
	assert.Equal(t, want, s.SourceID())
	assert.True(t, strings.HasSuffix(s.SourceID().String(), "/l"), "SourceID = %q, want the typed path's identity %q", s.SourceID(), want)
}

// Linux names the directory through procfs, so an entry under it and its relative imports lie under the root.
func TestHostPath_AModuleRootThroughADirectorysDescriptorLoads(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("only Linux names a directory's descriptor by the directory's path")
	}
	m := t.TempDir()
	writeHostPathFile(t, filepath.Join(m, "a.yammm"), "schema \"a\"\n\nimport \"./b\" as b\n\ntype T {\n\tid String primary\n\t--> TO (one) b.U\n}\n")
	writeHostPathFile(t, filepath.Join(m, "b.yammm"), "schema \"b\"\n\ntype U {\n\tid String primary\n}\n")
	d, err := os.Open(m)
	require.NoError(t, err)
	defer d.Close()
	root := fmt.Sprintf("/dev/fd/%d", d.Fd())
	_, err = schema.Load(t.Context(), filepath.Join(m, "a.yammm"), schema.WithModuleRoot(root))
	assert.NoError(t, err, root)
}

func TestHostPath_ARefusedEntryIsNamedOnceAsTyped(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{filepath.Join(dir, "missing.yammm"), filepath.Join(dir, "x\xffq.yammm")} {
		_, err := schema.Load(t.Context(), p)
		require.Error(t, err, p)
		msg, named := err.Error(), strconv.Quote(p)
		// An unquoted repeat, as a path error's own text, counts too.
		bare := strings.Count(msg, p)
		if strings.Contains(named, p) {
			bare -= strings.Count(msg, named)
		}
		assert.Equal(t, 1, strings.Count(msg, named), "%q %s", p, named)
		assert.Zero(t, bare, "%q %s", p, named)
	}
	t.Chdir(dir)
	_, err := schema.Load(t.Context(), "nope.yammm")
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), `read "nope.yammm":`)
		assert.Equal(t, 1, strings.Count(err.Error(), "nope.yammm"))
	}
}

// The dot-dot element is evaluated on the text for both the read and the identity, so the file beside the
// link is read. The kernel would climb out of the link's target.
func TestHostPath_AnEntryIsReadAtTheFileItsIdentityNames(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs elevation on Windows")
	}
	dir := t.TempDir()
	writeHostPathFile(t, filepath.Join(dir, "x.yammm"), "schema \"text\"\n\ntype T {\n\tid String primary\n}\n")
	writeHostPathFile(t, filepath.Join(dir, "real", "x.yammm"), "schema \"kernel\"\n\ntype T {\n\tid String primary\n}\n")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "real", "deep"), 0o750))
	require.NoError(t, os.Symlink(filepath.Join(dir, "real", "deep"), filepath.Join(dir, "link")))
	// Built by hand: filepath.Join would clean the ".." away.
	s, err := schema.Load(t.Context(), filepath.Join(dir, "link")+"/../x.yammm")
	require.NoError(t, err)
	want, err := location.SourceIDFromPath(filepath.Join(dir, "x.yammm"))
	require.NoError(t, err)
	assert.Equal(t, "text", s.Name())
	assert.Equal(t, want, s.SourceID())
}

// soloSchema imports nothing, so a load of it never needs its module root. importingSchema imports lib/dep,
// which a root holding lib/dep.yammm serves.
const (
	soloSchema      = "schema \"solo\"\n\ntype T {\n\tid String primary\n}\n"
	importingSchema = "schema \"main\"\n\nimport \"lib/dep\" as dep\n\ntype T {\n\tid String primary\n}\n"
	depSchema       = "schema \"dep\"\n\ntype D {\n\tid String primary\n}\n"
)

func TestLoad_RefusesAnExplicitModuleRootThatIsNotADirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"solo.yammm":    soloSchema,
		"main.yammm":    importingSchema,
		"lib/dep.yammm": depSchema,
		"plain":         "",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	plain := filepath.Join(dir, "plain")
	// The refusal reads as Unix's ENOTDIR on every host, Windows included.
	const notDirectory = "not a directory"
	type refusal struct {
		name  string
		root  string
		cause string // a missing path's cause is the host's own text
	}
	refusals := []refusal{
		{"a missing path", filepath.Join(dir, "missing"), ""},
		{"a regular file", plain, notDirectory},
		{"a path under a regular file", filepath.Join(plain, "sub"), notDirectory},
	}
	// The message opens with the root as given, and its cause names where the link resolves it.
	if err := os.Symlink(dir, filepath.Join(dir, "via")); err == nil {
		refusals = append(refusals, refusal{"a regular file through a linked directory", filepath.Join(dir, "via", "plain"), notDirectory})
	}
	for _, entry := range []string{"solo.yammm", "main.yammm"} {
		for _, c := range refusals {
			t.Run(entry+", "+c.name, func(t *testing.T) {
				t.Parallel()
				checkRefusedRoot(t, filepath.Join(dir, entry), c.root, c.cause)
			})
		}
		// A ".." after a regular file takes its parent on the text, as every path the loader resolves does.
		for name, root := range map[string]string{"an existing directory": dir, "a regular file's parent, spelled through it": plain + string(filepath.Separator) + ".."} {
			t.Run(entry+", "+name, func(t *testing.T) {
				t.Parallel()
				s, err := schema.Load(context.Background(), filepath.Join(dir, entry), schema.WithModuleRoot(root))
				assert.False(t, s.IsZero(), "Load under module root %s failed: %s", root, err)
				assert.NoError(t, err, root)
			})
		}
	}
}

// checkRefusedRoot never stops the test, so a goroutine may call it.
func checkRefusedRoot(t *testing.T, entry, root, cause string) {
	t.Helper()
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(context.Background(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	assert.True(t, s.IsZero(), "Load returned a schema under module root %s", root)
	var issues []diag.Issue
	for issue := range res.Issues() {
		issues = append(issues, issue)
	}
	if !assert.Len(t, issues, 1, "%s", res) {
		return
	}
	got := issues[0]
	assert.Equal(t, diag.Fatal, got.Severity())
	assert.Equal(t, diag.E_LOAD_IO_FAILURE, got.Code())
	for _, want := range []string{"invalid module root " + strconv.Quote(root), cause} {
		assert.Contains(t, got.Message(), want)
	}
	// The message quotes the root, so a base in bytes that are not UTF-8 is counted as it reads there,
	// escaped.
	assert.Equal(t, 1, strings.Count(got.Message(), strings.Trim(strconv.Quote(filepath.Base(root)), `"`)), got.Message())
}

// An in-memory load's root names its sources' identities, so it needs no directory there.
func TestLoadSourcesWithEntry_TakesARootNoDirectoryHolds(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "missing")
	sources := map[string][]byte{
		"entry.yammm": []byte("schema \"entry\"\n\nimport \"./dep\" as dep\n\ntype T {\n\tid String primary\n}\n"),
		"dep.yammm":   []byte(depSchema),
	}
	s, err := schema.LoadSourcesWithEntry(context.Background(), sources, "entry.yammm", schema.WithModuleRoot(root))
	assert.False(t, s.IsZero(), "LoadSourcesWithEntry under root %s failed: %s", root, err)
	assert.NoError(t, err, root)
}

// A root that is a regular file, or lies under one, gives no source key an identity.
func TestLoadSourcesWithEntry_RefusesARootThatIsNoDirectoryAtTheStart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	require.NoError(t, os.WriteFile(plain, nil, 0o600))
	solo := []byte("schema \"solo\"\n\ntype T {\n\tid String primary\n}\n")
	for _, root := range []string{plain, filepath.Join(plain, "sub")} {
		for _, key := range []string{"entry.yammm", filepath.Join(dir, "entry.yammm")} {
			_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{key: solo}, key, schema.WithModuleRoot(root))
			re, ok := errors.AsType[*diag.ResultError](err)
			require.True(t, ok, "root %s, key %s: got %v, want one issue", root, key, err)
			require.Equal(t, 1, re.Result.Len(), "%s %s", root, key)
			for issue := range re.Result.Issues() {
				assert.Equal(t, diag.Fatal, issue.Severity(), "%s %s", root, key)
				assert.Equal(t, diag.E_LOAD_IO_FAILURE, issue.Code(), "%s %s", root, key)
				assert.Equal(t, fmt.Sprintf("invalid module root %q: not a directory", root), issue.Message(), "%s %s", root, key)
			}
		}
	}
}

// A missing plain WithModuleRoot root loads, since it may name the keys of sources that are not on disk. It
// does so after a found root too: the option passed last names the root and its origin.
func TestLoadSourcesWithEntry_AnExplicitRootIsOpenedAsLoadOpensIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	entry := filepath.Join(dir, "solo.yammm")
	require.NoError(t, os.WriteFile(entry, []byte(soloSchema), 0o600))
	plain := filepath.Join(dir, "plain")
	require.NoError(t, os.WriteFile(plain, nil, 0o600))
	sources := map[string][]byte{entry: []byte(soloSchema)}

	for _, row := range []struct {
		root  string
		loads bool
	}{{plain, false}, {filepath.Join(dir, "missing"), true}, {filepath.Join(plain, "sub"), false}} {
		root := row.root
		_, want := schema.Load(t.Context(), entry, schema.WithModuleRoot(root))
		require.Error(t, want, root)
		_, got := schema.LoadSourcesWithEntry(t.Context(), sources, entry, loadopt.ModuleRoot[schema.Option](root, diag.ModuleRootExplicit))
		if assert.Error(t, got, root) {
			assert.Equal(t, want.Error(), got.Error(), root)
		}
		if re, ok := errors.AsType[*diag.ResultError](got); assert.True(t, ok, root) {
			assert.True(t, re.Result.HasFatal(), "under the found explicit root %q the refusal %v is no Fatal", root, got)
		}
		_, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(root))
		if row.loads {
			assert.NoError(t, err, "WithModuleRoot(%q) failed a load that imports nothing", root)
			found := loadopt.ModuleRoot[schema.Option](dir, diag.ModuleRootExplicit)
			_, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, found, schema.WithModuleRoot(root))
			assert.NoError(t, err, "WithModuleRoot(%q) after a found explicit root failed a load that imports nothing", root)
		} else if assert.Error(t, err, root) {
			assert.Equal(t, want.Error(), err.Error(), "WithModuleRoot(%q) gave another error than Load's", root)
		}
	}
	_, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(dir))
	assert.NoError(t, err)
}

// The schema's directory does not exist yet, and the schema imports nothing.
func TestLoadSourcesWithEntry_AFoundRootIsOpenedAtItsFirstImport(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing")
	entry := filepath.Join(missing, "solo.yammm")
	sources := map[string][]byte{entry: []byte(soloSchema)}
	for _, origin := range []string{diag.ModuleRootDiscovered, diag.ModuleRootDefault} {
		s, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, loadopt.ModuleRoot[schema.Option](missing, origin))
		if assert.NoError(t, err, "a %s root that does not exist failed a load that imports nothing", origin) {
			assert.False(t, s.IsZero(), origin)
		}
	}
}

// Load runs the ladder itself, so it refuses a root found by another ladder rather than ignore the origin it
// carries.
func TestLoad_RefusesAFoundRoot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	entry := filepath.Join(dir, "solo.yammm")
	require.NoError(t, os.WriteFile(entry, []byte(soloSchema), 0o600))
	_, err := schema.Load(t.Context(), entry, loadopt.ModuleRoot[schema.Option](dir, diag.ModuleRootDiscovered))
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), "schema.Load does not take the ModuleRoot option")
	}
}

// A path that names nothing is the schema's to correct, an Error E_IMPORT_RESOLVE. A file the filesystem
// cannot read is the filesystem's, a Fatal E_LOAD_IO_FAILURE at the declaration.
func TestLoad_AnImportIsReadAsTheEntryIsRead(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name     string
		setup    func(t *testing.T, dir string)
		code     diag.Code
		severity diag.Severity
	}{
		{"a missing file", func(*testing.T, string) {}, diag.E_IMPORT_RESOLVE, diag.Error},
		{"a path under a regular file", func(t *testing.T, dir string) {
			t.Helper()
			writeHostPathFile(t, filepath.Join(dir, "sub"), "x")
		}, diag.E_IMPORT_RESOLVE, diag.Error},
		{"a directory", func(t *testing.T, dir string) {
			t.Helper()
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub", "dep.yammm"), 0o750))
		}, diag.E_LOAD_IO_FAILURE, diag.Fatal},
		{"a file the process may not read", func(t *testing.T, dir string) {
			t.Helper()
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("the host lets this process read a file of mode 0")
			}
			p := filepath.Join(dir, "sub", "dep.yammm")
			writeHostPathFile(t, p, sandboxedZone)
			require.NoError(t, os.Chmod(p, 0))
		}, diag.E_LOAD_IO_FAILURE, diag.Fatal},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, importerOf("main", [2]string{"./sub/dep", "Zone"}))
			row.setup(t, dir)
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "the import loaded")
			wantCounts(t, res, map[diag.Code]int{row.code: 1})
			for issue := range res.Issues() {
				assert.Equal(t, row.severity, issue.Severity())
				assert.Equal(t, 3, issue.Span().Start.Line)
			}
		})
	}
}

// On a case-insensitive filesystem "./Common" finds common.yammm, and a load that took it would key one file
// under two names.
func TestLoad_AnImportSpelledOtherThanTheDiskIsRefused(t *testing.T) {
	t.Parallel()
	probe := t.TempDir()
	writeHostPathFile(t, filepath.Join(probe, "x.yammm"), "")
	if _, err := os.Stat(filepath.Join(probe, "X.yammm")); err != nil {
		t.Skip("the filesystem is case-sensitive, so no other spelling finds a file")
	}
	for name, c := range map[string]struct{ path, typed, disk string }{
		"a file":      {"./Common", "Common.yammm", "common.yammm"},
		"a directory": {"./Lib/common", "Lib", "lib"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeHostPathFile(t, filepath.Join(dir, "common.yammm"), sandboxedZone)
			writeHostPathFile(t, filepath.Join(dir, "lib", "common.yammm"), sandboxedZone)
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, importerOf("main", [2]string{"./common", "Zone"}, [2]string{c.path, "Zone"}))
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "import %q loaded", c.path)
			wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
			want := `spells "` + c.typed + `", which the disk spells "` + c.disk + `"`
			for issue := range res.Issues() {
				assert.Equal(t, 4, issue.Span().Start.Line)
				assert.Contains(t, issue.Message(), want)
			}
		})
	}
}

// The rule holds the import's own text, with or without a module root. An importer reached through another
// spelling of its directory still imports as the disk spells the import.
func TestLoad_AnImportIsJudgedOnTheElementsItSpells(t *testing.T) {
	t.Parallel()
	probe := t.TempDir()
	writeHostPathFile(t, filepath.Join(probe, "x.yammm"), "")
	if _, err := os.Stat(filepath.Join(probe, "X.yammm")); err != nil {
		t.Skip("the filesystem is case-sensitive, so no other spelling finds a file")
	}
	t.Run("the importer's directory spelled otherwise", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeHostPathFile(t, filepath.Join(dir, "sub", "dep.yammm"), sandboxedZone)
		writeHostPathFile(t, filepath.Join(dir, "sub", "main.yammm"), importerOf("main", [2]string{"./dep", "Zone"}))
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), filepath.Join(dir, "SUB", "main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		require.False(t, s.IsZero(), "drew %v; the import spells only dep, as the disk does", issueCodes(res))
		require.Zero(t, res.Len(), "%v", issueCodes(res))
	})
	t.Run("no module root", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeHostPathFile(t, filepath.Join(dir, "common.yammm"), sandboxedZone)
		entry := filepath.Join(dir, "main.yammm")
		sources := map[string][]byte{
			entry:                              []byte(importerOf("main", [2]string{"./Common", "Zone"})),
			filepath.Join(dir, "common.yammm"): []byte(sandboxedZone),
		}
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithWarnings(warn))
		})
		require.True(t, s.IsZero(), `import "./Common" loaded`)
		wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
		for issue := range res.Issues() {
			assert.Contains(t, issue.Message(), `spells "Common.yammm", which the disk spells "common.yammm"`)
		}
	})
	// A name that folds alike is printed escaped. A decoy is a name beside the file that does not match the
	// typed spelling caselessly, and sorts before the file.
	for _, row := range []struct{ name, disk, typed, decoy string }{
		{"full case folding, SS", "\u00df", "SS", ""},
		{"full case folding, ff", "\ufb00", "ff", ""},
		{"the Kelvin sign", "\u212a", "k", ""},
		{"Cherokee, the capital on disk", "\u13a0", "\uab70", ""},
		{"Cherokee, the small letter on disk", "\uab70", "\u13a0", ""},
		{"iota beside a mark that comes first", "\u03af", "\u038a", "\u0301\u03b9"},
		{"a canonical twin, decomposed before folding", "\u03ac", "\u1f71", ""},
	} {
		disk, typed, decoy := row.disk, row.typed, row.decoy
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeHostPathFile(t, filepath.Join(dir, disk+".yammm"), sandboxedZone)
			if decoy != "" {
				writeHostPathFile(t, filepath.Join(dir, decoy+".yammm"), sandboxedZone)
			}
			if _, err := os.Stat(filepath.Join(dir, typed+".yammm")); err != nil {
				t.Skip("the filesystem does not find the file under this spelling")
			}
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, importerOf("main", [2]string{"./" + typed, "Zone"}))
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
			for issue := range res.Issues() {
				want := "spells " + strconv.QuoteToASCII(typed+".yammm") + ", which the disk spells " + strconv.QuoteToASCII(disk+".yammm")
				assert.Contains(t, issue.Message(), want)
			}
		})
	}
	t.Run("normalization alone", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		disk := "cafe\u0301.yammm" // decomposed
		writeHostPathFile(t, filepath.Join(dir, disk), sandboxedZone)
		if _, err := os.Stat(filepath.Join(dir, "caf\u00e9.yammm")); err != nil {
			t.Skip("the filesystem tells the normalization forms apart")
		}
		entry := filepath.Join(dir, "main.yammm")
		writeHostPathFile(t, entry, importerOf("main", [2]string{"./caf\u00e9", "Zone"}))
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
		})
		wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
		for issue := range res.Issues() {
			assert.Contains(t, issue.Message(), `spells "caf\u00e9.yammm", which the disk spells "cafe\u0301.yammm"`)
		}
	})
	t.Run("case and normalization at once", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		disk := "Ét.yammm" // upper case, decomposed
		writeHostPathFile(t, filepath.Join(dir, disk), sandboxedZone)
		if _, err := os.Stat(filepath.Join(dir, "ét.yammm")); err != nil {
			t.Skip("the filesystem tells the spellings apart")
		}
		entry := filepath.Join(dir, "main.yammm")
		writeHostPathFile(t, entry, importerOf("main", [2]string{"./ét", "Zone"}))
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
		})
		wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
		for issue := range res.Issues() {
			assert.Contains(t, issue.Message(), "which the disk spells "+strconv.QuoteToASCII(disk))
		}
	})
}

func writeMarker(t *testing.T, dir, content string) {
	t.Helper()
	path := filepath.Join(dir, moduleroot.Marker)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600), path)
}

// The import reaches outside the entry directory, so without discovery this load fails.
func TestLoad_DiscoversMarker(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root, entry := writeModuleTree(t)
	writeMarker(t, root, "# project root\n")

	s, err := schema.Load(t.Context(), entry)
	require.NoError(t, err)
	assert.Equal(t, canonicalPath(t, root), s.ModuleRoot())
}

// The entry directory is the module root when no marker stands above it.
func TestLoad_NoMarkerKeepsTheEntryDirectory(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	dir := t.TempDir()
	path := filepath.Join(dir, "solo.yammm")
	require.NoError(t, os.WriteFile(path, []byte("schema \"solo\"\n\ntype T {\n\tid String primary\n}\n"), 0o600))

	s, res := schema.Load(t.Context(), path)
	require.NoError(t, res)
	assert.Equal(t, canonicalPath(t, dir), s.ModuleRoot())
}

// The severity is Error, not Fatal: the marker is user content that its author corrects.
func TestLoad_MalformedMarkerFailsTheLoad(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root, entry := writeModuleTree(t)
	writeMarker(t, root, "module example.com/thing\n")

	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
	})
	assert.True(t, s.IsZero(), "a malformed marker must not produce a schema")
	require.Error(t, diagtest.Err(res))
	assert.False(t, res.HasFatal(), "a malformed marker is Error severity, reported as an invalid schema is, not Fatal")

	var found bool
	for issue := range res.Issues() {
		if issue.Code() == diag.E_LOAD_MODULE_ROOT_MALFORMED {
			found = true
			details := map[string]string{}
			for _, d := range issue.Details() {
				details[d.Key] = d.Value
			}
			assert.Equal(t, rootIdentity(t, root), details[diag.DetailKeyModuleRoot])
			assert.Equal(t, diag.ModuleRootDiscovered, details[diag.DetailKeyModuleRootOrigin])
		}
	}
	assert.True(t, found, "no E_LOAD_MODULE_ROOT_MALFORMED in %v", res)
}

// An explicit root wins before discovery runs, so a caller can override a marker it did not put there, a
// broken one included.
func TestLoad_ExplicitRootDoesNotReadTheMarker(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root, entry := writeModuleTree(t)
	writeMarker(t, root, "definitely not a comment\n")

	s, err := schema.Load(t.Context(), entry, schema.WithModuleRoot(root))
	require.NoError(t, err)
	assert.Equal(t, canonicalPath(t, root), s.ModuleRoot())
}

// A synthetic root stands in for the module root, and gogen derives its embedded keys from it.
func TestModuleRoot_ReportsSyntheticRoot(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"assets/main.yammm": []byte("schema \"main\"\n\nimport \"assets/dep\" as dep\n\ntype T {\n\tid String primary\n\t--> USES (one) dep.P\n}\n"),
		"assets/dep.yammm":  []byte("schema \"dep\"\n\ntype P {\n\tpid String primary\n}\n"),
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "assets/main.yammm",
		schema.WithSyntheticRoot("embedded://app"), schema.WithSourcesOnly(true))
	require.NoError(t, err)
	assert.Equal(t, "embedded://app", s.ModuleRoot())
}
