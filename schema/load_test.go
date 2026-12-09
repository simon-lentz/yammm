package schema_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// requireOK fails the test when result carries errors, logging every
// collected issue first so load failures are diagnosable.
func requireOK(t *testing.T, result diag.Result) {
	t.Helper()
	if diagtest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Unexpected issue: %v", issue)
		}
	}
	assert.NoError(t, diagtest.Err(result), "Unexpected errors: %v", result)
}

// loadOK loads source from a string and requires success: a non-nil
// schema with no error diagnostics (each issue logged on failure).
func loadOK(t *testing.T, source string) schema.Schema {
	t.Helper()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), source, "test.yammm", schema.WithWarnings(warn))
	})
	requireOK(t, result)
	require.False(t, s.IsZero())
	return s
}

// loadErr loads source from a string and requires failure: a zero schema
// with error diagnostics. Returns the result for code-level assertions.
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
	// Note: YAMMM grammar uses `name Type` syntax, not `name: Type`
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
	// Completely invalid syntax that can't be recovered
	source := `not a valid schema at all!!!`
	loadErr(t, source)
}

func TestString_DisallowsImports(t *testing.T) {
	source := `schema "test" import "./other"`
	loadErr(t, source)
}

// TestWithImportsAllowed_TrueIsTheDefault is the control for the false arm
// below: the same import under WithImportsAllowed(true) is processed, so it
// fails to resolve rather than being refused.
func TestWithImportsAllowed_TrueIsTheDefault(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	tmpDir := t.TempDir()
	source := `schema "test"

import "foo" as f

type Bar {
	id String primary
}`
	sources := map[string][]byte{
		filepath.Join(tmpDir, "test.yammm"): []byte(source),
	}

	_, err := schema.LoadSourcesWithEntry(
		ctx, sources, filepath.Join(tmpDir, "test.yammm"),
		loadopt.WithImportsAllowed[schema.Option](true), schema.WithModuleRoot(tmpDir),
	)
	require.NotErrorIs(t, err, diag.E_IMPORT_NOT_ALLOWED, "imports were refused under WithImportsAllowed(true): %s", err)
	require.ErrorIs(t, err, diag.E_IMPORT_RESOLVE, "expected the module-style import to be processed and miss under the root: %s", err)
}

func TestWithImportsAllowed_FalseRejectsImports(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	tmpDir := t.TempDir()

	source := `schema "test"

import "./foo" as f

type Bar {
	id String primary
}`

	sources := map[string][]byte{
		filepath.Join(tmpDir, "test.yammm"): []byte(source),
	}

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(
			ctx, sources, filepath.Join(tmpDir, "test.yammm"),
			loadopt.WithImportsAllowed[schema.Option](false), schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn),
		)
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagtest.Err(result))

	// Verify the specific diagnostic code
	var foundCode bool
	for issue := range result.Issues() {
		if issue.Code() == diag.E_IMPORT_NOT_ALLOWED {
			foundCode = true
			break
		}
	}
	assert.True(t, foundCode, "expected E_IMPORT_NOT_ALLOWED diagnostic")
}

func TestString_DataTypeResolution_PreservesCase(t *testing.T) {
	// Verify datatype references preserve declared case end-to-end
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

	// Verify datatypes are indexed with preserved case
	nameType, ok := s.DataType("Name")
	require.True(t, ok, "should find DataType 'Name' (not 'name')")
	assert.Equal(t, "Name", nameType.Name())

	emailType, ok := s.DataType("Email")
	require.True(t, ok, "should find DataType 'Email' (not 'email')")
	assert.Equal(t, "Email", emailType.Name())

	// Verify property constraints reference correct names
	person, ok := s.Type("Person")
	require.True(t, ok)

	fullName, ok := person.Property("fullName")
	require.True(t, ok)
	alias, ok := fullName.Constraint().(schema.AliasConstraint)
	require.True(t, ok)
	assert.Equal(t, "Name", alias.DataTypeName(), "should preserve 'Name' case")

	// Verify resolution works (lookup by name matches)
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
	// Create two schemas where "beta.yammm" would be selected lexicographically
	// but we explicitly select "gamma.yammm" as entry
	sources := map[string][]byte{
		"beta.yammm":  []byte(`schema "beta" type BetaType { id String primary }`),
		"gamma.yammm": []byte(`schema "gamma" type GammaType { name String primary }`),
	}
	ctx := t.Context()

	// Explicitly select gamma.yammm as entry (not beta which comes first lexicographically)
	s, err := schema.LoadSourcesWithEntry(ctx, sources, "gamma.yammm", schema.WithModuleRoot("/project"))

	require.False(t, s.IsZero())
	assert.Equal(t, "gamma", s.Name(), "should load gamma schema, not beta")
	require.NoError(t, err)

	// Verify gamma's type is present
	_, ok := s.Type("GammaType")
	assert.True(t, ok, "GammaType should exist in loaded schema")
}

func TestSourcesWithEntry_FallbackToLexicographic(t *testing.T) {
	sources := map[string][]byte{
		"beta.yammm":  []byte(`schema "beta" type BetaType { id String primary }`),
		"alpha.yammm": []byte(`schema "alpha" type AlphaType { name String primary }`),
	}
	ctx := t.Context()

	// Empty entry path should fall back to lexicographic order (alpha comes first)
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

	// Request an entry that doesn't exist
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
	// Create a temporary directory and file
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
	// Create a temporary directory with multiple files
	tmpDir := t.TempDir()

	// Create common.yammm
	commonPath := filepath.Join(tmpDir, "common.yammm")
	commonContent := `schema "common" type Base { id String primary }`
	err := os.WriteFile(commonPath, []byte(commonContent), 0o600)
	require.NoError(t, err)

	// Create main.yammm that imports common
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
	// Create a temporary directory with cyclic imports
	tmpDir := t.TempDir()

	// Create a.yammm that imports b
	aPath := filepath.Join(tmpDir, "a.yammm")
	aContent := `schema "a" import "./b"`
	err := os.WriteFile(aPath, []byte(aContent), 0o600)
	require.NoError(t, err)

	// Create b.yammm that imports a (cycle)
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
	// Create a temporary directory
	tmpDir := t.TempDir()

	// Create common.yammm
	commonPath := filepath.Join(tmpDir, "common.yammm")
	commonContent := `schema "common" type Base { id String }`
	err := os.WriteFile(commonPath, []byte(commonContent), 0o600)
	require.NoError(t, err)

	// Create main.yammm with duplicate import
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
	// Create a temporary directory
	tmpDir := t.TempDir()

	// Create a schema file
	otherPath := filepath.Join(tmpDir, "other.yammm")
	err := os.WriteFile(otherPath, []byte(`schema "other"`), 0o600)
	require.NoError(t, err)

	// Create main.yammm with reserved keyword alias
	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./other" as type` // "type" is reserved
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err)

	ctx := t.Context()
	s, result := schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir))

	assert.True(t, s.IsZero())
	require.Error(t, result)
}

func TestLoad_PathEscape(t *testing.T) {
	// Create a temporary directory structure with nested folders
	tmpDir := t.TempDir()
	moduleRoot := filepath.Join(tmpDir, "project")
	require.NoError(t, os.Mkdir(moduleRoot, 0o750))

	// Create an "escaped" schema outside the module root but inside tmpDir
	outsidePath := filepath.Join(tmpDir, "escaped.yammm")
	escapedContent := `schema "escaped"`
	require.NoError(t, os.WriteFile(outsidePath, []byte(escapedContent), 0o600))

	// Create a schema file inside the module root
	mainPath := filepath.Join(moduleRoot, "main.yammm")
	// Import attempts to escape the module root
	mainContent := `schema "main" import "../escaped"`
	err := os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err)

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagtest.Err(result))

	// Verify the error is about path escape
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
	// Create a temporary directory structure
	tmpDir := t.TempDir()
	subDir := filepath.Join(tmpDir, "subdir")
	require.NoError(t, os.Mkdir(subDir, 0o750))

	// Create a schema file in subdir
	schemaPath := filepath.Join(subDir, "test.yammm")
	content := `schema "test" type Person { name String primary }`
	require.NoError(t, os.WriteFile(schemaPath, []byte(content), 0o600))

	// Create a symlink to the schema
	linkPath := filepath.Join(tmpDir, "link.yammm")
	if err := os.Symlink(schemaPath, linkPath); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}

	ctx := t.Context()

	// Load via symlink
	s1, result1 := schema.Load(ctx, linkPath)
	require.False(t, s1.IsZero())
	require.NoError(t, result1)

	// Load directly
	s2, result2 := schema.Load(ctx, schemaPath)
	require.False(t, s2.IsZero())
	require.NoError(t, result2)

	// Both should resolve to the same SourceID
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

	// Verify the expression operator (the hook returns expr.Expression directly)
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

	// Create target.yammm
	targetPath := filepath.Join(tmpDir, "target.yammm")
	targetContent := `schema "target" type Entity { id String primary }`
	require.NoError(t, os.WriteFile(targetPath, []byte(targetContent), 0o600))

	// Create main.yammm with a relation to the imported type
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

	// TargetID.SchemaPath should be the imported schema, not main
	assert.NotEqual(t, s.SourceID(), rel.TargetID().SchemaPath(), "targetID should point to imported schema")
}

func TestLoad_CrossSchemaCompositionTargetID(t *testing.T) {
	tmpDir := t.TempDir()

	// Create component.yammm with a part type
	componentPath := filepath.Join(tmpDir, "component.yammm")
	componentContent := `schema "component" part type Widget { id String }`
	require.NoError(t, os.WriteFile(componentPath, []byte(componentContent), 0o600))

	// Create main.yammm with a composition to the imported part type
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

	// TargetID.SchemaPath should be the imported schema, not main
	assert.NotEqual(t, s.SourceID(), rel.TargetID().SchemaPath(), "targetID should point to imported schema")
}

// TestString_SchemaNilWhenErrorsExist verifies:
// the Schema is zero whenever the load returns an error.
// This test uses a validation error (undefined type reference) rather than a parse error
// to ensure the invariant holds through the completion phase.
func TestString_SchemaNilWhenErrorsExist(t *testing.T) {
	// Schema with an undefined type reference in a relation
	source := `schema "test"
type Person {
	name String
	--> FRIEND NonExistentType
}`
	ctx := t.Context()

	s, err := schema.LoadString(ctx, source, "test.yammm")

	// schema must be nil when errors exist
	require.Error(t, err, "should have validation errors for undefined type")
	require.True(t, s.IsZero(), "the schema must be zero beside an error")
}

// TestSources_RecoveryAfterParseFailure verifies that the loader properly cleans up
// internal state after a parse failure, allowing subsequent loads to succeed.
// Regression: loadingSchemas markers must be cleared on all exit paths to prevent
// false "import cycle" errors.
func TestSources_RecoveryAfterParseFailure(t *testing.T) {
	ctx := t.Context()
	tmpDir := t.TempDir()

	// Step 1: Attempt to load schema with parse error
	brokenSources := map[string][]byte{
		"main.yammm": []byte(`schema "main"
type Person {
	INVALID SYNTAX HERE
}`),
	}

	s1, err := schema.LoadSourcesWithEntry(ctx, brokenSources, "main.yammm", schema.WithModuleRoot(tmpDir))
	require.Error(t, err, "should have parse errors")
	require.True(t, s1.IsZero(), "schema should be nil on errors")

	// Step 2: Fix the schema and reload (simulating user fixing the file)
	// This MUST succeed - if loadingSchemas was not cleaned up properly,
	// this would fail with a false "import cycle" error.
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

// TestLoad_CrossSchemaInheritance_AllProperties verifies that cross-schema
// inheritance properly inherits properties via AllProperties().
func TestLoad_CrossSchemaInheritance_AllProperties(t *testing.T) {
	tmpDir := t.TempDir()

	// Create base.yammm with base type
	basePath := filepath.Join(tmpDir, "base.yammm")
	baseContent := `schema "base"
type Base {
	id String primary
	name String
}`
	require.NoError(t, os.WriteFile(basePath, []byte(baseContent), 0o600))

	// Create derived.yammm that imports and extends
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

	// Verify inherited properties are visible
	allProps := slices.Collect(child.AllProperties())
	propNames := make([]string, len(allProps))
	for i, p := range allProps {
		propNames[i] = p.Name()
	}

	assert.Contains(t, propNames, "id", "should inherit 'id' from Base")
	assert.Contains(t, propNames, "name", "should inherit 'name' from Base")
	assert.Contains(t, propNames, "age", "should have own 'age' property")
	assert.Len(t, allProps, 3, "should have exactly 3 properties (2 inherited + 1 own)")

	// Verify own properties are accessible
	props := slices.Collect(child.Properties())
	assert.Len(t, props, 1, "should have 1 own property")
	assert.Equal(t, "age", props[0].Name())

	// Verify supertype relationship
	superTypes := slices.Collect(child.SuperTypes())
	require.Len(t, superTypes, 1)
	assert.Equal(t, "Base", superTypes[0].Name())
}

// TestSources_RecoveryAfterImportFailure verifies that the loader cleans up
// loadingSchemas markers for both the main schema and its imports when an import
// fails. This tests cascading cleanup.
func TestSources_RecoveryAfterImportFailure(t *testing.T) {
	ctx := t.Context()
	tmpDir := t.TempDir()

	// Step 1: Load with broken import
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

	// Step 2: Fix the helper and reload
	// Both main.yammm AND helper.yammm markers must have been cleaned up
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

// TestLoad_MultiImportSameLevel verifies that a schema importing multiple other
// schemas at the same level correctly resolves references to all of them.
func TestLoad_MultiImportSameLevel(t *testing.T) {
	tmpDir := t.TempDir()

	// Create b.yammm
	bPath := filepath.Join(tmpDir, "b.yammm")
	bContent := `schema "b" type Entity { id String primary }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	// Create c.yammm
	cPath := filepath.Join(tmpDir, "c.yammm")
	cContent := `schema "c" type Other { name String primary }`
	require.NoError(t, os.WriteFile(cPath, []byte(cContent), 0o600))

	// Create a.yammm that imports both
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

	// Verify both cross-schema relations are properly resolved
	for _, rel := range assocs {
		assert.False(t, rel.TargetID().IsZero(),
			"relation %s targetID should be resolved", rel.Name())
	}

	// Verify imports are present
	imports := slices.Collect(s.Imports())
	require.Len(t, imports, 2, "should have 2 imports")

	aliases := make([]string, len(imports))
	for i, imp := range imports {
		aliases[i] = imp.Alias()
	}
	assert.Contains(t, aliases, "b")
	assert.Contains(t, aliases, "c")
}

// TestLoad_NestedImports verifies that nested import chains work correctly:
// A imports B, B imports D. A should only see its own imports (b), not transitive (d).
func TestLoad_NestedImports(t *testing.T) {
	tmpDir := t.TempDir()

	// Create d.yammm (deepest)
	dPath := filepath.Join(tmpDir, "d.yammm")
	dContent := `schema "d" type Deep { id String primary }`
	require.NoError(t, os.WriteFile(dPath, []byte(dContent), 0o600))

	// Create b.yammm that imports d
	bPath := filepath.Join(tmpDir, "b.yammm")
	bContent := `schema "b"
import "./d" as d
type Middle extends d.Deep { name String }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	// Create a.yammm that imports b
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

	// Verify A only has import for B, not D (D is B's transitive dependency)
	imports := slices.Collect(s.Imports())
	require.Len(t, imports, 1, "A should only have 1 import (b), not transitive (d)")
	assert.Equal(t, "b", imports[0].Alias())

	// Verify Top type inherits correctly through the chain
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

// TestLoad_DiamondImportPattern verifies that diamond-shaped import graphs work:
// A imports B and C, both B and C import D.
func TestLoad_DiamondImportPattern(t *testing.T) {
	tmpDir := t.TempDir()

	// Create d.yammm (common dependency)
	dPath := filepath.Join(tmpDir, "d.yammm")
	dContent := `schema "d" type Shared { id String primary }`
	require.NoError(t, os.WriteFile(dPath, []byte(dContent), 0o600))

	// Create b.yammm that imports d
	bPath := filepath.Join(tmpDir, "b.yammm")
	bContent := `schema "b"
import "./d" as d
type BType extends d.Shared { bProp String }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	// Create c.yammm that also imports d
	cPath := filepath.Join(tmpDir, "c.yammm")
	cContent := `schema "c"
import "./d" as d
type CType extends d.Shared { cProp String }`
	require.NoError(t, os.WriteFile(cPath, []byte(cContent), 0o600))

	// Create a.yammm that imports both b and c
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

	// Both relations should be resolved
	for _, rel := range assocs {
		assert.False(t, rel.TargetID().IsZero(),
			"relation %s targetID should be resolved", rel.Name())
	}

	// Verify A has 2 imports (b and c)
	imports := slices.Collect(s.Imports())
	require.Len(t, imports, 2, "A should have 2 imports (b and c)")
}

// TestLoad_PathEscape_MultiLevel verifies that multiple levels of ".." path
// escape attempts are blocked by the rootLoader.
func TestLoad_PathEscape_MultiLevel(t *testing.T) {
	// Create a temporary directory structure: tmpDir/project/subdir
	tmpDir := t.TempDir()
	moduleRoot := filepath.Join(tmpDir, "project")
	subdir := filepath.Join(moduleRoot, "subdir")
	require.NoError(t, os.MkdirAll(subdir, 0o750))

	// Create an "escaped" schema two levels up (outside tmpDir/project)
	outsidePath := filepath.Join(tmpDir, "escaped.yammm")
	require.NoError(t, os.WriteFile(outsidePath, []byte(`schema "escaped"`), 0o600))

	// Create a schema file in subdir that tries ../../escaped
	mainPath := filepath.Join(subdir, "main.yammm")
	mainContent := `schema "main" import "../../escaped"`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagtest.Err(result))

	// Verify the error is about path escape
	found := false
	for _, issue := range slices.Collect(result.Issues()) {
		if strings.Contains(issue.Message(), "escapes the module root") {
			found = true
			break
		}
	}
	assert.True(t, found, "Expected path escape error for multi-level escape, got: %v", result)
}

// TestLoad_SymlinkEscape verifies that symlinks pointing outside the module
// root are properly blocked when used in import paths.
func TestLoad_SymlinkEscape(t *testing.T) {
	// Create directory structure: tmpDir/project (module root), tmpDir/outside
	tmpDir := t.TempDir()
	moduleRoot := filepath.Join(tmpDir, "project")
	require.NoError(t, os.Mkdir(moduleRoot, 0o750))

	outsideDir := filepath.Join(tmpDir, "outside")
	require.NoError(t, os.Mkdir(outsideDir, 0o750))

	// Create target schema outside the module root
	targetPath := filepath.Join(outsideDir, "secret.yammm")
	require.NoError(t, os.WriteFile(targetPath, []byte(`schema "secret"`), 0o600))

	// Create a symlink inside module root that points outside
	symlinkPath := filepath.Join(moduleRoot, "link.yammm")
	if err := os.Symlink(targetPath, symlinkPath); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}

	// Create main schema that imports via the symlink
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

// linkRefusal is the reason E_PATH_ESCAPE names for an import whose text stays
// under the root and that a symbolic link with an absolute target refuses.
const linkRefusal = "a symbolic link on the path is absolute"

// requireLinkRefusal holds result to one E_PATH_ESCAPE for importPath naming
// the absolute-link rule, with no wider root offered: no wider root takes the
// link.
func requireLinkRefusal(t *testing.T, result diag.Result, importPath string) {
	t.Helper()
	requireOneEscape(t, result, importPath, linkRefusal, false)
}

// requireOneEscape holds result to one E_PATH_ESCAPE for importPath naming
// reason, offering a wider root exactly when widen holds.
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

// TestLoad_ALinkIsRefusedByWhereItsTargetLies holds the two link refusals
// apart. A relative link that leads out of a defaulted root is followed by a
// root that holds its target, so its message offers one; a relative link that
// reaches a link with an absolute target is refused under every root, so its
// message offers none.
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

// TestLoad_ALinkIsJudgedOnTheWalkTheRootTakes holds the link refusal to the
// directories os.Root reaches: a ".." in a link's target leaves the directory a
// link on the way led to, not the one the import's text names. The walk goes on
// past the root, so an outward link that reaches an absolute one is refused as
// absolute, with no wider root offered, since the wider root refuses it too.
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
	// In each root d leads to s/t, and s/t/l.yammm to ../q.yammm, which the
	// walk reads as s/q.yammm and the import's text as q.yammm.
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
	// A chain of n links whose first leads out of its root: l.yammm to
	// ../cN/h1.yammm, each hK.yammm to the next, the last to a file.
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
}

// TestLoad_BoundaryPath_AtRoot verifies that imports at the exact module root
// boundary work correctly.
func TestLoad_BoundaryPath_AtRoot(t *testing.T) {
	tmpDir := t.TempDir()

	// Create helper.yammm at the root level
	helperPath := filepath.Join(tmpDir, "helper.yammm")
	require.NoError(t, os.WriteFile(helperPath, []byte(`schema "helper" type Base { id String primary }`), 0o600))

	// Create main.yammm also at root level, importing helper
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

	// Verify the import worked
	user, ok := s.Type("User")
	require.True(t, ok)
	allProps := slices.Collect(user.AllProperties())
	assert.Len(t, allProps, 2) // id from Base + name from User
}

// TestLoad_SymlinkWithinModuleRoot_Blocked holds an absolute link to a file
// under the root to the link rule: os.Root refuses a symbolic link with an
// absolute target wherever it points, so the import draws the link message, and
// the default root offers no wider root, which would refuse it too. An entry
// file given to Load is resolved before the root opens, so a symlinked entry
// still loads (TestLoad_SymlinkCanonicalization).
func TestLoad_SymlinkWithinModuleRoot_Blocked(t *testing.T) {
	tmpDir := t.TempDir()
	subdir := filepath.Join(tmpDir, "subdir")
	require.NoError(t, os.Mkdir(subdir, 0o750))

	// Create target schema inside module root
	targetPath := filepath.Join(subdir, "target.yammm")
	require.NoError(t, os.WriteFile(targetPath, []byte(`schema "target" type Base { id String }`), 0o600))

	// Create a symlink at root level pointing to subdir target (within module root)
	symlinkPath := filepath.Join(tmpDir, "linked.yammm")
	if err := os.Symlink(targetPath, symlinkPath); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}

	// Create main schema that imports via the symlink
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

// TestLoad_ARelativeLinkInsideTheRootLoads holds the other half of os.Root's
// rule: a relative link whose target stays under the root is followed.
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

// TestLoad_ARelativeLinkThatClimbsOutIsALinkRefusal holds a relative link
// whose target leaves the root to the outward-link rule: the import's text
// stays under the root, so the link is what os.Root refuses, and a root given
// explicitly offers no other.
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

// TestLoad_DotDotInMiddleOfPath verifies that ".." components in the middle
// of a path are properly handled.
func TestLoad_DotDotInMiddleOfPath(t *testing.T) {
	tmpDir := t.TempDir()
	subdir := filepath.Join(tmpDir, "subdir")
	require.NoError(t, os.Mkdir(subdir, 0o750))

	// Create helper.yammm at root level
	helperPath := filepath.Join(tmpDir, "helper.yammm")
	require.NoError(t, os.WriteFile(helperPath, []byte(`schema "helper" type Base { id String primary }`), 0o600))

	// Create main.yammm in subdir that imports ../helper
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
	// This should work because "../helper" from subdir/ stays within module root
	require.False(t, s.IsZero(), "Relative import staying within root should work: %v", result)
	assert.NoError(t, diagtest.Err(result))
}

func TestString_CancellationReturnsError(t *testing.T) {
	source := `schema "test" type Person { name String }`

	// Create already-cancelled context
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	// Cancellation produces a fatal diagnostic with E_CONTEXT_CANCELLED
	assert.True(t, s.IsZero())
	require.True(t, result.HasFatal(), "cancellation should produce fatal diagnostic")

	// Verify the diagnostic uses E_CONTEXT_CANCELLED, not E_INTERNAL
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

	// Create a.yammm and b.yammm
	aPath := filepath.Join(tmpDir, "a.yammm")
	require.NoError(t, os.WriteFile(aPath, []byte(`schema "a" import "./b.yammm"`), 0o600))

	bPath := filepath.Join(tmpDir, "b.yammm")
	require.NoError(t, os.WriteFile(bPath, []byte(`schema "b" type X { id String }`), 0o600))

	// Create context that gets cancelled
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.True(t, result.HasFatal(), "cancellation should produce fatal diagnostic")
}

func TestLoad_TransitiveImportsChain(t *testing.T) {
	// Test A imports B, B imports C (transitive imports)
	moduleRoot := t.TempDir()

	// Create C (base)
	cPath := filepath.Join(moduleRoot, "c.yammm")
	require.NoError(t, os.WriteFile(cPath, []byte(`schema "c" type BaseType { name String primary }`), 0o600))

	// Create B (imports C)
	bPath := filepath.Join(moduleRoot, "b.yammm")
	bContent := `schema "b"
import "./c" as c
type Middle { id String primary --> BASE (one) c.BaseType }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	// Create A (imports B)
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
	// Test import cycle detection: A imports B, B imports A
	moduleRoot := t.TempDir()

	// Create A
	aPath := filepath.Join(moduleRoot, "a.yammm")
	aContent := `schema "a"
import "./b" as b
type TypeA { ref b.TypeB }`
	require.NoError(t, os.WriteFile(aPath, []byte(aContent), 0o600))

	// Create B (imports A, creating cycle)
	bPath := filepath.Join(moduleRoot, "b.yammm")
	bContent := `schema "b"
import "./a" as a
type TypeB { ref a.TypeA }`
	require.NoError(t, os.WriteFile(bPath, []byte(bContent), 0o600))

	ctx := t.Context()
	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	// Cycle should be detected
	assert.True(t, s.IsZero())
	require.Error(t, diagtest.Err(result))
	// Check for cycle error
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
	// Test loading from a path that doesn't exist
	ctx := t.Context()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, "/nonexistent/path/to/schema.yammm", schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal())
	assert.True(t, s.IsZero())
}

func TestSources_ImportBetweenSources(t *testing.T) {
	// Test Sources with one in-memory schema importing another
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
	// Test that Sources handles context cancellation
	moduleRoot := t.TempDir()

	mainPath := filepath.Join(moduleRoot, "main.yammm")
	mainContent := []byte(`schema "main" type Person { name String }`)

	sources := map[string][]byte{
		mainPath: mainContent,
	}

	// Create cancelled context
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	s, result := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, sources, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal(), "cancellation should produce fatal diagnostic")
	assert.True(t, s.IsZero())
}

func TestLoad_MultipleImports(t *testing.T) {
	// Test loading schema with multiple imports
	moduleRoot := t.TempDir()

	// Create three helper schemas
	helper1Path := filepath.Join(moduleRoot, "helper1.yammm")
	require.NoError(t, os.WriteFile(helper1Path, []byte(`schema "helper1" type Type1 { name String primary }`), 0o600))

	helper2Path := filepath.Join(moduleRoot, "helper2.yammm")
	require.NoError(t, os.WriteFile(helper2Path, []byte(`schema "helper2" type Type2 { id String primary value Integer }`), 0o600))

	helper3Path := filepath.Join(moduleRoot, "helper3.yammm")
	require.NoError(t, os.WriteFile(helper3Path, []byte(`schema "helper3" type Type3 { id String primary flag Boolean }`), 0o600))

	// Main imports all three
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
	// Test String with invalid syntax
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
	// Test that String handles context cancellation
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
	// Test diamond import pattern: A->B, A->C, B->D, C->D
	// This tests that D is only loaded once
	moduleRoot := t.TempDir()

	// D is the base
	dPath := filepath.Join(moduleRoot, "d.yammm")
	require.NoError(t, os.WriteFile(dPath, []byte(`schema "d" type BaseD { name String primary }`), 0o600))

	// B imports D
	bPath := filepath.Join(moduleRoot, "b.yammm")
	require.NoError(t, os.WriteFile(bPath, []byte(`schema "b"
import "./d" as d
type TypeB { id String primary --> REF (one) d.BaseD }`), 0o600))

	// C imports D
	cPath := filepath.Join(moduleRoot, "c.yammm")
	require.NoError(t, os.WriteFile(cPath, []byte(`schema "c"
import "./d" as d
type TypeC { id String primary --> REF (one) d.BaseD }`), 0o600))

	// A imports B and C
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

// TestString_InvariantUnknownProperty verifies that an invariant referencing
// a property that does not exist on the type produces E_UNKNOWN_PROPERTY when
// loaded end-to-end from source text.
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

// TestString_InvariantValidProperty verifies that a schema with valid
// invariants referencing existing properties compiles successfully end-to-end.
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

	// Verify both invariant expressions survived the pipeline
	for _, inv := range invs {
		require.NotNil(t, expr.InvariantExpression(inv),
			"invariant %q expression should survive load pipeline", inv.Name())
	}
}

// TestString_InvariantLambdaUnknownProperty verifies that a lambda parameter
// accessing a nonexistent property on a composition target type produces
// E_UNKNOWN_PROPERTY when loaded end-to-end from source text.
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

// writeTwoRootsOverACommonImport sets up a tempdir with:
//   - common.yammm — a leaf schema shared as a transitive import
//   - root_a.yammm, root_b.yammm — two independent roots both importing common
//
// Returns the tempdir path. Fixtures live only for the test's duration via t.TempDir().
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

// resolveImportSchema returns the resolved Schema for the import with the
// given alias on s. Fails the test if no such import is present.
func resolveImportSchema(t *testing.T, s schema.Schema, alias string) schema.Schema {
	t.Helper()
	imp, ok := s.ImportByAlias(alias)
	require.True(t, ok, "import alias %q not found on schema %q", alias, s.Name())
	resolved := imp.Schema()
	require.False(t, resolved.IsZero(), "import %q on schema %q has no resolved schema", alias, s.Name())
	return resolved
}

func TestLoad_EachCallCompilesItsOwnSchemas(t *testing.T) {
	// Two independent Loads share no state.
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

	// Each Load materialized its own common-schema instance.
	if resolveImportSchema(t, sA, "c") == resolveImportSchema(t, sB, "c") {
		t.Error("independent Loads must produce independent Schema records for shared imports")
	}
}

// canonicalPath is the existing path as its directories list it, read by
// [yammmtest.DiskSpelling], which shares no code with the loader's resolver.
func canonicalPath(t *testing.T, path string) string {
	t.Helper()
	spelled, err := yammmtest.DiskSpelling(path)
	if err != nil {
		t.Fatal(err)
	}
	return spelled
}

// rootIdentity is canonicalPath written as an identity, NFC and '/'-separated
// on every host: the form a module_root detail carries.
func rootIdentity(t *testing.T, path string) string {
	t.Helper()
	return norm.NFC.String(filepath.ToSlash(canonicalPath(t, path)))
}

// writeModuleTree writes a two-file module-style layout under a fresh
// temp root: sub/entry.yammm imports lib/dep.yammm by module path.
// Returns (root, entryPath).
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

// TestModuleRoot_Recorded pins Schema.ModuleRoot across every load form:
// the canonicalized WithModuleRoot value when given, the entry directory
// for a plain Load, the canonicalized root for the in-memory loaders
// (including the "." form), and "" for LoadString. Imported sub-schemas
// record the same root as their entry.
func TestModuleRoot_Recorded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("load default is entry dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, "solo.yammm")
		require.NoError(t, os.WriteFile(path, []byte("schema \"solo\"\n\ntype T {\n\tid String primary\n}\n"), 0o600))
		// A marker in the entry file's OWN directory makes this assertion
		// independent of whatever sits above the temp root, and the nearest-
		// ancestor rule means it names exactly the directory asserted below.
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

// TestLoad_MalformedNumericLiterals pins the lexer-level rejection of
// prefixed/suffixed numeric forms: the load fails with E_SYNTAX and the
// message names the malformed literal itself, in both expression and
// constraint-bound positions — not an oblique "mismatched input" pointing
// past it.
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

// TestLoad_FloatExponentForms pins the documented numeric-literal grammar:
// the exponent sign is optional, so the signless form loads identically to
// the signed ones.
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

// TestWithSourcesOnly pins the hermetic-load contract: with the option, an
// import that misses the pre-registered set fails with E_IMPORT_RESOLVE even
// when a matching file exists on disk under the module root — the filesystem
// fallback is structurally skipped. Without the option the same layout loads
// via the disk fallback; with the full set pre-registered the option is
// satisfied entirely in memory.
func TestWithSourcesOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	entrySrc := []byte("schema \"entry\"\n\nimport \"lib/dep\" as dep\n\ntype Thing {\n\tid String primary\n\t--> USES (one) dep.Part\n}\n")
	depSrc := []byte("schema \"dep\"\n\ntype Part {\n\tpart_id String primary\n}\n")

	t.Run("miss fails instead of reading disk", func(t *testing.T) {
		t.Parallel()
		root, _ := writeModuleTree(t) // dep exists ON DISK under root
		_, err := schema.LoadSourcesWithEntry(ctx, map[string][]byte{
			"sub/entry.yammm": entrySrc,
		}, "sub/entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot(root))
		require.Error(t, err, "expected the import miss to fail under WithSourcesOnly")
		assert.Contains(t, err.Error(), "not among the pre-registered sources")
	})

	t.Run("same layout loads via disk without the option", func(t *testing.T) {
		t.Parallel()
		root, _ := writeModuleTree(t)
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(ctx, map[string][]byte{
				"sub/entry.yammm": entrySrc,
			}, "sub/entry.yammm", schema.WithModuleRoot(root), schema.WithWarnings(warn))
		})
		requireOK(t, res)
		assert.Equal(t, "entry", s.Name())
	})

	t.Run("false is the default and keeps the disk fallback", func(t *testing.T) {
		t.Parallel()
		root, _ := writeModuleTree(t)
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(ctx, map[string][]byte{
				"sub/entry.yammm": entrySrc,
			}, "sub/entry.yammm", schema.WithSourcesOnly(false), schema.WithModuleRoot(root), schema.WithWarnings(warn))
		})
		requireOK(t, res)
		assert.Equal(t, "entry", s.Name())
	})

	t.Run("complete in-memory set satisfies the option", func(t *testing.T) {
		t.Parallel()
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(ctx, map[string][]byte{
				"sub/entry.yammm": entrySrc,
				"lib/dep.yammm":   depSrc,
			}, "sub/entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot(t.TempDir()), schema.WithWarnings(warn))
		})
		requireOK(t, res)
		assert.Equal(t, "entry", s.Name())
	})
}

// TestWithSourcesOnly_SymlinkedImportDir pins that in-memory resolution is
// independent of filesystem state. The module root contains lib -> real (a
// symlinked directory on both the entry and import paths) and the on-disk
// files hold garbage; the pre-registered sources must still resolve, because
// source registration, entry selection, and import lookup all derive the
// same SourceID from the same textual root-relative key — no step resolves
// the joined path against the filesystem. A symlink-resolved registration
// paired with a textual lookup would miss and fail the load.
func TestWithSourcesOnly_SymlinkedImportDir(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "real"), 0o750))
	if err := os.Symlink("real", filepath.Join(root, "lib")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// The on-disk bytes are garbage: any code path that reads the joined key
	// paths from disk (or resolves them through the symlink) fails loudly
	// instead of silently shadowing the pre-registered content.
	require.NoError(t, os.WriteFile(filepath.Join(root, "real", "entry.yammm"), []byte("NOT A SCHEMA"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "real", "dep.yammm"), []byte("NOT A SCHEMA"), 0o600))

	depSrc := []byte("schema \"dep\"\n\ntype Part {\n\tpart_id String primary\n}\n")
	for name, importDecl := range map[string]string{
		"module-style import": `import "lib/dep" as dep`,
		"relative import":     `import "./dep" as dep`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			entrySrc := []byte("schema \"entry\"\n\n" + importDecl + "\n\ntype Thing {\n\tid String primary\n\t--> USES (one) dep.Part\n}\n")
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(ctx, map[string][]byte{
					"lib/entry.yammm": entrySrc,
					"lib/dep.yammm":   depSrc,
				}, "lib/entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			requireOK(t, res)
			require.False(t, s.IsZero())
			assert.Equal(t, "entry", s.Name())
		})
	}
}

// diamondSources returns a diamond-shaped import graph of the given depth.
// Each level's two branch schemas import the same next-level schema, so the
// graph has 2^depth import paths and only 3*depth+1 schemas.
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

// TestLoadSources_DiamondClosureRegistrationLinear guards the cost of
// cache-hit closure registration on diamond-shaped import graphs. Per-path
// traversal makes Load exponential in depth, per-schema traversal keeps it
// linear, so doubling the depth about doubles a per-schema load and squares a
// per-path one. The assertion is that ratio rather than a wall clock: a clock
// reports the host, and its bound tripped in CI on correct code.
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

	// The floor keeps a load too fast to measure from inflating the ratio. 64
	// sits far above the ~2 a per-schema traversal costs for twice the depth
	// and far below the 2^12 a per-path one costs.
	const floor = 10 * time.Millisecond
	base := max(load(12), floor)
	doubled := load(24)

	require.Less(t, doubled, 64*base,
		"diamond closure registration must be per-schema, not per-import-path: depth 24 took %s against depth 12's %s",
		doubled, base)
}
