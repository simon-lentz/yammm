package schema_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/module"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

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

	_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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

	_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, sources, "nonexistent.yammm", schema.WithModuleRoot("/project"), schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal())
	assert.Contains(t, result.String(), "not found in sources")
}

func TestSourcesWithEntry_EmptySources(t *testing.T) {
	sources := map[string][]byte{}
	ctx := t.Context()

	_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, sources, "main.yammm", schema.WithModuleRoot("/project"), schema.WithWarnings(warn))
	})

	require.True(t, result.HasFatal())
	assert.Contains(t, result.String(), "no sources provided")
}

func TestLoad_FileNotFound(t *testing.T) {
	ctx := t.Context()

	_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	assert.Equal(t, "main", s.Name())
	require.NoError(t, diagnostictest.Err(result), "Unexpected errors: %v", result)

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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagnostictest.Err(result))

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
	assert.Equal(t, s.SourceID(), rel.TargetID().SourceID())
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
	assert.Equal(t, s.SourceID(), rel.TargetID().SourceID())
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagnostictest.Err(result), "Unexpected errors: %v", result)

	ownerType, ok := s.Type("Owner")
	require.True(t, ok)

	assocs := slices.Collect(ownerType.Associations())
	require.Len(t, assocs, 1)

	rel := assocs[0]
	assert.False(t, rel.TargetID().IsZero(), "relation targetID should be resolved")
	assert.Equal(t, "Entity", rel.TargetID().Name())

	assert.NotEqual(t, s.SourceID(), rel.TargetID().SourceID(), "targetID should point to imported schema")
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagnostictest.Err(result), "Unexpected errors: %v", result)

	containerType, ok := s.Type("Container")
	require.True(t, ok)

	comps := slices.Collect(containerType.Compositions())
	require.Len(t, comps, 1)

	rel := comps[0]
	assert.False(t, rel.TargetID().IsZero(), "composition targetID should be resolved")
	assert.Equal(t, "Widget", rel.TargetID().Name())

	assert.NotEqual(t, s.SourceID(), rel.TargetID().SourceID(), "targetID should point to imported schema")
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, derivedPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagnostictest.Err(result))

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
	const mainPersonHead = `schema "main"
import "./helper"
type Person {
	name String primary
}`
	ctx := t.Context()
	tmpDir := t.TempDir()

	brokenSources := map[string][]byte{
		"main.yammm":   []byte(mainPersonHead),
		"helper.yammm": []byte(`INVALID`),
	}

	s1, err := schema.LoadSourcesWithEntry(ctx, brokenSources, "main.yammm", schema.WithModuleRoot(tmpDir))
	require.Error(t, err)
	require.True(t, s1.IsZero())

	fixedSources := map[string][]byte{
		"main.yammm": []byte(mainPersonHead),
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagnostictest.Err(result), "Unexpected errors: %v", result)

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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagnostictest.Err(result), "Unexpected errors: %v", result)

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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should not be nil. Errors: %v", result)
	require.NoError(t, diagnostictest.Err(result), "Unexpected errors: %v", result)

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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagnostictest.Err(result))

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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagnostictest.Err(result))

	requireLinkRefusal(t, result, "./link")
}

// linkRefusal is the reason E_PATH_ESCAPE names when a symbolic link with an absolute target refuses the
// import.
const linkRefusal = "a symbolic link on the path is absolute"

// No wider root takes an absolute link, so the message must offer none.
func requireLinkRefusal(t *testing.T, result diagnostic.Result, importPath string) {
	t.Helper()
	requireOneEscape(t, result, importPath, linkRefusal, false)
}

func requireOneEscape(t *testing.T, result diagnostic.Result, importPath, reason string, widen bool) {
	t.Helper()
	var got []string
	found := 0
	for issue := range result.Issues() {
		got = append(got, issue.Code().String()+": "+issue.Message())
		if issue.Code() == schema.E_PATH_ESCAPE && strings.Contains(issue.Message(), strconv.Quote(importPath)+" is refused: "+reason+";") &&
			strings.Contains(issue.Message(), "would widen") == widen {
			found++
		}
	}
	assert.Equal(t, 1, found, "%q %q %v: %q", importPath, reason, widen, got)
	assert.Len(t, got, 1, "%q %q %v", importPath, reason, widen)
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
			_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			requireOneEscape(t, result, tt.importPath, tt.reason, tt.widen)
		})
	}

	wide := filepath.Join(root, "main.yammm")
	require.NoError(t, os.WriteFile(wide, []byte(`schema "main" import "./out"`), 0o600))
	_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), wide, schema.WithModuleRoot(tmp), schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(result), "the wider root the message offers takes the outward link")
}

// A cancellation between two imports stops the load, though the second import fails before it reads a source.
func TestLoad_ACancellationBetweenImportsStopsTheLoad(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeHostPathFile(t, filepath.Join(root, "dep.yammm"), "schema \"dep\"\n\nabstract type Base {\n\tid String primary\n\tcode String @index\n}\n\ntype C extends Base {\n\tcode String\n}\n")
	entry := filepath.Join(root, "main.yammm")
	writeHostPathFile(t, entry, "schema \"main\"\n\nimport \"./dep\" as d\nimport \"./missing\" as m\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := schema.Load(ctx, entry, schema.WithModuleRoot(root), schema.WithWarnings(func(diagnostic.Issue) { cancel() }))
	require.ErrorIs(t, err, diagnostic.E_CONTEXT_CANCELLED)
	assert.NotContains(t, err.Error(), "./missing", "the import after the cancellation is not read")
}

// A link cycle that climbs back to the root never leaves it, so it is a read failure.
func TestLoad_ALinkCycleThroughTheRootIsNoEscape(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "sub"), 0o750))
	if err := os.Symlink(filepath.FromSlash("sub/../l.yammm"), filepath.Join(root, "l.yammm")); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}
	entry := filepath.Join(root, "main.yammm")
	writeHostPathFile(t, entry, "schema \"main\"\n\nimport \"./l\" as l\n")
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	assert.Equal(t, map[diagnostic.Code]int{schema.E_LOAD_IO_FAILURE: 1}, codeCounts(res))
}

// A later declaration of a bound alias is not read, since the duplicate alias is its report.
func TestLoad_ASecondDeclarationOfABoundAliasIsNotRead(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeHostPathFile(t, filepath.Join(root, "dep.yammm"), depSchema)
	entry := filepath.Join(root, "main.yammm")
	writeHostPathFile(t, entry, "schema \"main\"\n\nimport \"./dep\" as d\nimport \"./missing\" as d\n\ntype T {\n\tid String primary\n}\n")
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	assert.Equal(t, []string{
		"E_DUPLICATE_IMPORT@4:1 alias \"d\" already used for import \"./dep\"; use explicit 'as' to disambiguate\n" +
			"    existing: import \"./dep\"\n    new:      import \"./missing\"",
	}, issueLines(res))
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

	load := func(t *testing.T, root, importPath string, opts ...schema.Option) diagnostic.Result {
		t.Helper()
		entry := filepath.Join(root, "main.yammm")
		require.NoError(t, os.WriteFile(entry, []byte(`schema "main" import "`+importPath+`"`), 0o600))
		_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, append(opts, schema.WithWarnings(warn))...)
		})
		return result
	}
	t.Run("an absolute link the walk reaches", func(t *testing.T) {
		requireOneEscape(t, load(t, absolute, "./d/l"), "./d/l", linkRefusal, false)
	})
	t.Run("an outward link the walk reaches", func(t *testing.T) {
		requireOneEscape(t, load(t, outward, "./d/l"), "./d/l", "a symbolic link on the path leads outside the module root", true)
		require.NoError(t, diagnostictest.Err(load(t, outward, "./d/l", schema.WithModuleRoot(tmp))), "the wider root the message offers takes the walk")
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
		require.NoError(t, diagnostictest.Err(load(t, root, "./l", schema.WithModuleRoot(tmp))), "the wider root the message offers takes the chain")
	})
	t.Run("an outward chain longer than a root follows", func(t *testing.T) {
		root := chain(9)
		requireOneEscape(t, load(t, root, "./l"), "./l", "the path meets more than 8 symbolic links, the most a module root follows", false)
		require.Error(t, diagnostictest.Err(load(t, root, "./l", schema.WithModuleRoot(tmp))), "no root takes a chain past os.Root's link limit")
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
func requireReadFailure(t *testing.T, result diagnostic.Result) {
	t.Helper()
	var got []string
	failures := 0
	for issue := range result.Issues() {
		got = append(got, issue.Code().String()+": "+issue.Message())
		switch issue.Code() {
		case schema.E_LOAD_IO_FAILURE:
			if issue.Severity() == diagnostic.Fatal {
				failures++
			}
		case schema.E_PATH_ESCAPE:
			failures = -1
		}
	}
	assert.Equal(t, 1, failures, "%q", got)
}

func TestLoad_BoundaryPath_AtRoot(t *testing.T) {
	tmpDir := t.TempDir()

	helperPath := filepath.Join(tmpDir, "helper.yammm")
	require.NoError(t, os.WriteFile(helperPath, []byte(`schema "helper" type Base { id String primary }`), 0o600))

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./helper" type User extends helper.Base { name String }`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	ctx := t.Context()
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Schema should load: %v", result)
	require.NoError(t, diagnostictest.Err(result))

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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero(), "an absolute link loaded")
	requireLinkRefusal(t, result, "./linked")

	defaulted, defaultResult := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, mainPath, schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})

	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	require.False(t, s.IsZero(), "Relative import staying within root should work: %v", result)
	assert.NoError(t, diagnostictest.Err(result))
}

func TestString_CancellationReturnsError(t *testing.T) {
	source := `schema "test" type Person { name String }`

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.True(t, result.HasFatal(), "cancellation should produce fatal diagnostic")

	var foundCancelled bool
	for issue := range result.Issues() {
		assert.NotEqual(t, diagnostic.E_INTERNAL, issue.Code(),
			"cancellation should not be reported as E_INTERNAL diagnostic")
		if issue.Code() == diagnostic.E_CONTEXT_CANCELLED {
			foundCancelled = true
		}
	}
	assert.True(t, foundCancelled, "expected E_CONTEXT_CANCELLED diagnostic")
}

func TestString_DeadlineExceededReturnsError(t *testing.T) {
	source := `schema "test"`

	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-1*time.Second))
	defer cancel()

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.True(t, result.HasFatal(), "deadline exceeded should produce fatal diagnostic")

	var foundCancelled bool
	for issue := range result.Issues() {
		if issue.Code() == diagnostic.E_CONTEXT_CANCELLED {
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

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	require.False(t, s.IsZero())
	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	assert.NoError(t, diagnostictest.Err(result))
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	assert.True(t, s.IsZero())
	require.Error(t, diagnostictest.Err(result))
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

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, sources, derivedPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})
	if diagnostictest.Err(result) != nil {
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

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(ctx, aPath, schema.WithModuleRoot(moduleRoot), schema.WithWarnings(warn))
	})

	require.False(t, s.IsZero())
	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Error: %v", issue)
		}
	}
	assert.NoError(t, diagnostictest.Err(result))
}

func TestString_InvariantUnknownProperty(t *testing.T) {
	t.Parallel()

	source := `schema "test"

type Person {
	name String
	! "bad_check" fake_property != ""
}`
	ctx := t.Context()

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	require.Error(t, diagnostictest.Err(result), "should have validation errors for unknown property")
	require.True(t, s.IsZero(), "the schema must be zero beside an error")

	found := false
	for _, issue := range slices.Collect(result.Issues()) {
		if issue.Code() == schema.E_UNKNOWN_PROPERTY {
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

	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, source, "test.yammm", schema.WithWarnings(warn))
	})

	require.Error(t, diagnostictest.Err(result), "should have validation errors for unknown property on LineItem")
	require.True(t, s.IsZero(), "the schema must be zero beside an error")

	found := false
	for _, issue := range slices.Collect(result.Issues()) {
		if issue.Code() == schema.E_UNKNOWN_PROPERTY {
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

	assert.True(t, resolveImportSchema(t, sA, "c") != resolveImportSchema(t, sB, "c"), "independent loads give independent records of a shared import") //nolint:testifylint // != on a record handle compares identity; assert.NotEqual compares content
}

// canonicalPath reads the path's spelling with [yammmtest.DiskSpelling], which shares no code with the
// loader's resolver.
func canonicalPath(t *testing.T, path string) string {
	t.Helper()
	spelled, err := yammmtest.DiskSpelling(path)
	require.NoError(t, err)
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
	require.NoError(t, os.WriteFile(entry, []byte(moduleEntrySchema), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "lib", "dep.yammm"), []byte(moduleDepSchema), 0o600))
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
		require.NoError(t, os.WriteFile(path, []byte(soloSchema), 0o600))
		// A marker in the entry file's own directory makes this assertion independent of whatever sits above
		// the temp root.
		require.NoError(t, os.WriteFile(filepath.Join(dir, module.Marker), nil, 0o600))
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(ctx, path, schema.WithWarnings(warn))
		})
		requireOK(t, res)
		assert.Equal(t, canonicalPath(t, dir), s.ModuleRoot())
	})

	t.Run("with module root, entry and import record it", func(t *testing.T) {
		t.Parallel()
		root, entry := writeModuleTree(t)
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadString(ctx, sSchema, "inline.yammm", schema.WithWarnings(warn))
		})
		requireOK(t, res)
		assert.Empty(t, s.ModuleRoot())
	})

	t.Run("sources with entry records canonicalized dot", func(t *testing.T) {
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
			require.True(t, res.HasCode(schema.E_SYNTAX), "want E_SYNTAX, got: %v", diagnostictest.Err(res))
			assert.Contains(t, diagnostictest.Err(res).Error(), "malformed numeric literal")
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
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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

var (
	hostPathDep   = testdataSchema("host_path_dep")
	hostPathEntry = testdataSchema("host_path_entry")
	// hostPathDepImporting replaces hostPathDep where the import has a relative import of its own.
	hostPathDepImporting = testdataSchema("host_path_dep_importing")
	hostPathLeaf         = testdataSchema("host_path_leaf")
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
				return loadOutcome(diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), writeHostPathModule(t, dir, "rel_main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name: "Load, composed directory, explicit root",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "caf\u00e9")
				return loadOutcome(diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), writeHostPathModule(t, dir, "rel_main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name: "Load, decomposed directory, explicit root",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "cafe\u0301")
				return loadOutcome(diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), writeHostPathModule(t, dir, "rel_main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				}))
			},
		},
		{
			name: "Load, decomposed directory, implicit root",
			run: func(t *testing.T, tmp string) (bool, string) {
				t.Helper()
				dir := filepath.Join(tmp, "cafe\u0301")
				return loadOutcome(diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
				return loadOutcome(diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
				return loadOutcome(diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
				return loadOutcome(diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
				one, resOne := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), filepath.Join(dir, `a\b.yammm`), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
				})
				two, resTwo := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
		load func(t *testing.T, root, path string) (schema.Schema, diagnostic.Result)
	}{
		{
			name: "Load",
			load: func(t *testing.T, root, path string) (schema.Schema, diagnostic.Result) {
				t.Helper()
				return diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), path, schema.WithModuleRoot(root), schema.WithWarnings(warn))
				})
			},
		},
		{
			name: "LoadSourcesWithEntry",
			load: func(t *testing.T, root, path string) (schema.Schema, diagnostic.Result) {
				t.Helper()
				return diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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

	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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

// loadSourcesOutcome loads the entry from memory as the editor does: keyed by its resolved host path, with
// its directory as the root and the import left on disk.
func loadSourcesOutcome(t *testing.T, dir string) (bool, string) {
	t.Helper()
	entry, err := hostpath.Resolve(writeHostPathModule(t, dir, "rel_main.yammm"))
	require.NoError(t, err)
	return loadOutcome(diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(),
			map[string][]byte{entry: []byte(hostPathEntry)}, entry, schema.WithModuleRoot(filepath.Dir(entry)), schema.WithWarnings(warn))
	}))
}

func loadOutcome(s schema.Schema, res diagnostic.Result) (bool, string) {
	return !s.IsZero() && diagnostictest.Err(res) == nil, fmt.Sprintf("schema loaded: %v, issues: %v", !s.IsZero(), issueCodes(res))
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

			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			want := rootIdentity(t, root)

			var detail, message string
			found := false
			for issue := range res.Issues() {
				if issue.Code() != schema.E_IMPORT_RESOLVE {
					continue
				}
				found, message = true, issue.Message()
				for _, d := range issue.Details() {
					if d.Key == diagnostic.DetailKeyModuleRoot {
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
			writeHostPathFile(t, filepath.Join(root, module.Marker), "module example.com/thing\n")
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, mainTypeSchema)

			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			want := rootIdentity(t, root)

			found := false
			for issue := range res.Issues() {
				if issue.Code() != schema.E_LOAD_MODULE_ROOT_MALFORMED {
					continue
				}
				found = true
				for _, d := range issue.Details() {
					if d.Key == diagnostic.DetailKeyModuleRoot {
						assert.Equal(t, want, d.Value, "the module_root detail is the marker directory's identity")
					}
				}
			}
			require.True(t, found, "no E_LOAD_MODULE_ROOT_MALFORMED in %v", issueCodes(res))
		})
	}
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
	require.ErrorContains(t, err, `read "nope.yammm":`)
	assert.Equal(t, 1, strings.Count(err.Error(), "nope.yammm"))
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
var (
	soloSchema      = testdataSchema("solo")
	importingSchema = testdataSchema("importing")
	depSchema       = testdataSchema("dep")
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
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(context.Background(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	assert.True(t, s.IsZero(), "Load returned a schema under module root %s", root)
	var issues []diagnostic.Issue
	for issue := range res.Issues() {
		issues = append(issues, issue)
	}
	if !assert.Len(t, issues, 1, "%s", res) {
		return
	}
	got := issues[0]
	assert.Equal(t, diagnostic.Fatal, got.Severity())
	assert.Equal(t, schema.E_LOAD_IO_FAILURE, got.Code())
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
	solo := []byte(soloSchema)
	for _, root := range []string{plain, filepath.Join(plain, "sub")} {
		for _, key := range []string{"entry.yammm", filepath.Join(dir, "entry.yammm")} {
			_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{key: solo}, key, schema.WithModuleRoot(root))
			re, ok := errors.AsType[*diagnostic.ResultError](err)
			require.True(t, ok, "root %s, key %s: got %v, want one issue", root, key, err)
			require.Equal(t, 1, re.Result.Len(), "%s %s", root, key)
			for issue := range re.Result.Issues() {
				assert.Equal(t, diagnostic.Fatal, issue.Severity(), "%s %s", root, key)
				assert.Equal(t, schema.E_LOAD_IO_FAILURE, issue.Code(), "%s %s", root, key)
				assert.Equal(t, fmt.Sprintf("invalid module root %q: not a directory", root), issue.Message(), "%s %s", root, key)
			}
		}
	}
}

// A root of in-memory sources may name the keys of sources that are not on disk, so a missing one loads.
func TestLoadSourcesWithEntry_RefusesARootAsLoadDoesUnlessItIsMissing(t *testing.T) {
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
		_, want := schema.Load(t.Context(), entry, schema.WithModuleRoot(row.root))
		require.ErrorIs(t, want, schema.E_LOAD_IO_FAILURE, row.root)
		_, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(row.root))
		if row.loads {
			require.NoError(t, err, "WithModuleRoot(%q) failed a load that imports nothing", row.root)
		} else {
			require.EqualError(t, err, want.Error(), "WithModuleRoot(%q) gave another error than Load's", row.root)
		}
	}
	_, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(dir))
	assert.NoError(t, err)
}

// A caller tells a missing schema file from an unreadable one by the host's error behind the failure.
func TestLoad_AFailedReadKeepsItsCause(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.yammm")
	writeHostPathFile(t, entry, "schema \"main\"\n\nimport \"./dep\" as d\n")
	require.NoError(t, os.Mkdir(filepath.Join(dir, "dep.yammm"), 0o750))
	missing := filepath.Join(dir, "missing")
	inMemory := map[string][]byte{"main.yammm": []byte(okSchema)}

	_, err := schema.Load(t.Context(), missing)
	require.ErrorIs(t, err, schema.E_LOAD_IO_FAILURE)
	require.ErrorIs(t, err, fs.ErrNotExist, "a missing entry")

	_, err = schema.Load(t.Context(), entry, schema.WithModuleRoot(missing))
	require.ErrorIs(t, err, fs.ErrNotExist, "a missing module root")

	_, err = schema.Load(t.Context(), entry)
	require.ErrorIs(t, err, schema.E_LOAD_IO_FAILURE)
	re, ok := errors.AsType[*diagnostic.ResultError](err)
	require.True(t, ok)
	require.Len(t, re.Unwrap(), 1, "an import that names a directory")
	require.NotErrorIs(t, err, fs.ErrNotExist)

	_, err = schema.LoadSourcesWithEntry(t.Context(), inMemory, "caf\xff.yammm", schema.WithModuleRoot(dir))
	require.ErrorIs(t, err, location.ErrInvalidUTF8Path)
	_, err = schema.LoadString(t.Context(), okSchema, "caf\xff")
	assert.ErrorIs(t, err, location.ErrInvalidUTF8Path)
}

// A path that names nothing is the schema's to correct, an Error E_IMPORT_RESOLVE. A file the filesystem
// cannot read is the filesystem's, a Fatal E_LOAD_IO_FAILURE at the declaration.
func TestLoad_AnImportIsReadAsTheEntryIsRead(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name     string
		setup    func(t *testing.T, dir string)
		code     diagnostic.Code
		severity diagnostic.Severity
	}{
		{"a missing file", func(*testing.T, string) {}, schema.E_IMPORT_RESOLVE, diagnostic.Error},
		{"a path under a regular file", func(t *testing.T, dir string) {
			t.Helper()
			writeHostPathFile(t, filepath.Join(dir, "sub"), "x")
		}, schema.E_IMPORT_RESOLVE, diagnostic.Error},
		{"a directory", func(t *testing.T, dir string) {
			t.Helper()
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub", "dep.yammm"), 0o750))
		}, schema.E_LOAD_IO_FAILURE, diagnostic.Fatal},
		{"a file the process may not read", func(t *testing.T, dir string) {
			t.Helper()
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("the host lets this process read a file of mode 0")
			}
			p := filepath.Join(dir, "sub", "dep.yammm")
			writeHostPathFile(t, p, sandboxedZone)
			require.NoError(t, os.Chmod(p, 0))
		}, schema.E_LOAD_IO_FAILURE, diagnostic.Fatal},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, importerOf("main", [2]string{"./sub/dep", "Zone"}))
			row.setup(t, dir)
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "the import loaded")
			wantCounts(t, res, map[diagnostic.Code]int{row.code: 1})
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
	schematest.RequireNoModuleRoot(t)
	probe := t.TempDir()
	writeHostPathFile(t, filepath.Join(probe, "x.yammm"), "")
	if _, err := os.Stat(filepath.Join(probe, "X.yammm")); err != nil {
		t.Skip("the filesystem is case-sensitive, so no other spelling finds a file")
	}
	for name, c := range map[string]struct {
		path, typed, disk string
		wider             bool // whether another module root can give the path another file
	}{
		"a file":                  {"./Common", "Common.yammm", "common.yammm", false},
		"a directory":             {"./Lib/common", "Lib", "lib", false},
		"a file from the root":    {"Common", "Common.yammm", "common.yammm", true},
		"a directory in the root": {"Lib/common", "Lib", "lib", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeHostPathFile(t, filepath.Join(dir, "common.yammm"), sandboxedZone)
			writeHostPathFile(t, filepath.Join(dir, "lib", "common.yammm"), sandboxedZone)
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, importerOf("main", [2]string{"./common", "Zone"}, [2]string{c.path, "Zone"}))
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "import %q loaded", c.path)
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
			want := `spells "` + c.typed + `", which the disk spells "` + c.disk + `"`
			for issue := range res.Issues() {
				assert.Equal(t, 4, issue.Span().Start.Line)
				assert.Contains(t, issue.Message(), want)
				assert.Equal(t, c.wider, strings.Contains(issue.Message(), "would widen resolution"), issue.Message())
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
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithWarnings(warn))
		})
		require.True(t, s.IsZero(), `import "./Common" loaded`)
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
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
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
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
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
		})
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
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
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
		})
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
		for issue := range res.Issues() {
			assert.Contains(t, issue.Message(), "which the disk spells "+strconv.QuoteToASCII(disk))
		}
	})
}

// An identity is in NFC, so two files of one NFC form are one source, and the load holds the first it reads.
func TestLoad_AnImportOfASecondFileOfOneIdentityIsRefused(t *testing.T) {
	t.Parallel()
	const composed, decomposed = "caf\u00e9", "cafe\u0301"
	held := func(typ string) string {
		return "schema \"" + typ + "\"\n\ntype " + typ + " {\n\tid String primary\n}\n"
	}
	for name, c := range map[string]struct {
		files        map[string]string
		names, holds string    // the two files of the refusal, or none for a load that succeeds
		apart        [2]string // the names that the filesystem must hold as two files
	}{
		"both in one file": {map[string]string{
			"main.yammm":          importerOf("main", [2]string{"./" + composed, "First"}, [2]string{"./" + decomposed, "Second"}),
			composed + ".yammm":   held("First"),
			decomposed + ".yammm": held("Second"),
		}, decomposed + ".yammm", composed + ".yammm", [2]string{composed, decomposed}},
		"an ASCII name": {map[string]string{
			"main.yammm":   importerOf("main", [2]string{"./K", "First"}, [2]string{"./\u212a", "Second"}),
			"K.yammm":      held("First"),
			"\u212a.yammm": held("Second"),
		}, "\u212a.yammm", "K.yammm", [2]string{"K", "\u212a"}},
		"the second from another file": {map[string]string{
			"main.yammm":          importerOf("main", [2]string{"./" + decomposed, "Second"}, [2]string{"./mid", "Sitemid"}),
			"mid.yammm":           importerOf("mid", [2]string{"./" + composed, "First"}),
			composed + ".yammm":   held("First"),
			decomposed + ".yammm": held("Second"),
		}, composed + ".yammm", decomposed + ".yammm", [2]string{composed, decomposed}},
		"two directories": {map[string]string{
			"main.yammm":            importerOf("main", [2]string{"./" + composed + "/x", "First"}, [2]string{"./" + decomposed + "/x", "Second"}),
			composed + "/x.yammm":   held("First"),
			decomposed + "/x.yammm": held("Second"),
		}, decomposed + "/x.yammm", composed + "/x.yammm", [2]string{composed, decomposed}},
		"through a link": {map[string]string{
			"main.yammm":            importerOf("main", [2]string{"./" + composed + "/x", "First"}, [2]string{"./link/x", "Second"}),
			composed + "/x.yammm":   held("First"),
			decomposed + "/x.yammm": held("Second"),
			"link->":                decomposed,
		}, decomposed + "/x.yammm", composed + "/x.yammm", [2]string{composed, decomposed}},
		"a second name that names no file": {map[string]string{
			"main.yammm":        importerOf("main", [2]string{"./" + composed, "First"}, [2]string{"./mid", "Sitemid"}),
			"mid.yammm":         importerOf("mid", [2]string{"./" + decomposed, "First"}),
			composed + ".yammm": held("First"),
		}, decomposed + ".yammm", composed + ".yammm", [2]string{composed, decomposed}},
		"one of the two alone": {map[string]string{
			"main.yammm":          importerOf("main", [2]string{"./" + decomposed, "Second"}),
			composed + ".yammm":   held("First"),
			decomposed + ".yammm": held("Second"),
		}, "", "", [2]string{composed, decomposed}},
		"two names that differ by case": {map[string]string{
			"main.yammm": importerOf("main", [2]string{"./K", "First"}, [2]string{"./k", "Second"}),
			"K.yammm":    held("First"),
			"k.yammm":    held("Second"),
		}, "", "", [2]string{"K", "k"}},
		"a ligature and its letters": {map[string]string{
			"main.yammm":   importerOf("main", [2]string{"./fi", "First"}, [2]string{"./\ufb01", "Second"}),
			"fi.yammm":     held("First"),
			"\ufb01.yammm": held("Second"),
		}, "", "", [2]string{"fi", "\ufb01"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, probe := range c.apart {
				writeHostPathFile(t, filepath.Join(dir, probe), probe)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != len(c.apart) {
				t.Skipf("the filesystem holds the two names as one: %v, %v", entries, err)
			}
			dir = sandboxTree(t, c.files)
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithWarnings(warn))
			})
			if c.names == "" {
				wantCounts(t, res, nil)
				return
			}
			assert.Equal(t, 1, codeCounts(res)[schema.E_IMPORT_RESOLVE], "%v", res)
			for issue := range res.Issues() {
				if issue.Code() != schema.E_IMPORT_RESOLVE {
					continue
				}
				quoted := func(name string) string { return strconv.QuoteToASCII(filepath.Join(dir, filepath.FromSlash(name))) }
				assert.Contains(t, issue.Message(), "it names "+quoted(c.names)+", and the load holds "+quoted(c.holds))
				assert.NotContains(t, issue.Message(), "would widen resolution")
			}
		})
	}
}

func writeMarker(t *testing.T, dir, content string) {
	t.Helper()
	path := filepath.Join(dir, module.Marker)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600), path)
}

// The import reaches outside the entry directory, so without discovery this load fails.
func TestLoad_DiscoversMarker(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	root, entry := writeModuleTree(t)
	writeMarker(t, root, "# project root\n")

	s, err := schema.Load(t.Context(), entry)
	require.NoError(t, err)
	assert.Equal(t, canonicalPath(t, root), s.ModuleRoot())
}

// The entry directory is the module root when no marker stands above it.
func TestLoad_NoMarkerKeepsTheEntryDirectory(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "solo.yammm")
	require.NoError(t, os.WriteFile(path, []byte(soloSchema), 0o600))

	s, res := schema.Load(t.Context(), path)
	require.NoError(t, res)
	assert.Equal(t, canonicalPath(t, dir), s.ModuleRoot())
}

// The severity is Error, not Fatal: the marker is user content that its author corrects.
func TestLoad_MalformedMarkerFailsTheLoad(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	root, entry := writeModuleTree(t)
	writeMarker(t, root, "module example.com/thing\n")

	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
	})
	assert.True(t, s.IsZero(), "a malformed marker must not produce a schema")
	require.Error(t, diagnostictest.Err(res))
	assert.False(t, res.HasFatal(), "a malformed marker is Error severity, reported as an invalid schema is, not Fatal")

	var found bool
	for issue := range res.Issues() {
		if issue.Code() == schema.E_LOAD_MODULE_ROOT_MALFORMED {
			found = true
			details := map[string]string{}
			for _, d := range issue.Details() {
				details[d.Key] = d.Value
			}
			assert.Equal(t, rootIdentity(t, root), details[diagnostic.DetailKeyModuleRoot])
			assert.Equal(t, diagnostic.ModuleRootDiscovered, details[diagnostic.DetailKeyModuleRootOrigin])
		}
	}
	assert.True(t, found, "no E_LOAD_MODULE_ROOT_MALFORMED in %v", res)
}

// An explicit root wins before discovery runs, so a caller can override a marker it did not put there, a
// broken one included.
func TestLoad_ExplicitRootDoesNotReadTheMarker(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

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

// backslashRule is what errImportBackslash states to a user, so a reworded refusal that stops naming the rule
// fails here.
const backslashRule = "an import path separates its segments with / and holds no backslash"

// A backslash reaches the path only through an escape, so every row writes one.
func TestImportPath_BackslashIsRefused(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	rows := []struct {
		name       string
		importPath string
	}{
		{"a relative path", `./a\b`},
		{"a parent-relative path", `../a\b`},
		{"a module-style path", `a\b`},
		{"a leading backslash", `\a`},
		{"a trailing backslash", `./a\`},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry,
				mainImporting(strings.ReplaceAll(row.importPath, `\`, `\\`)))

			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "import %q loaded", row.importPath)
			var got []string
			named := false
			for issue := range res.Issues() {
				got = append(got, issue.Code().String()+": "+issue.Message())
				if issue.Code() == schema.E_IMPORT_RESOLVE && strings.Contains(issue.Message(), backslashRule) {
					named = true
				}
			}
			assert.True(t, named, "no E_IMPORT_RESOLVE naming the separator rule; got %q", got)
		})
	}
}

// On Unix a backslash is an ordinary file-name character, so without the rule a\b.yammm is one file and the
// load would succeed. Windows reads the same import as the path a/b.
func TestImportPath_BackslashRefusalIsLoadBearing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a backslash is a path separator on Windows, so a\\b.yammm is not one file name")
	}
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, `a\b.yammm`),
		[]byte("schema \"dep\"\n\ntype Dep {\n\tid String primary\n}\n"), 0o600))
	entry := filepath.Join(root, "main.yammm")
	writeHostPathFile(t, entry,
		"schema \"main\"\n\nimport \"./a\\\\b\" as d\n\ntype T {\n\tid String primary\n\t--> USES (one) d.Dep\n}\n")

	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "the import reached the file a\\b.yammm names on this host")
	named := false
	for issue := range res.Issues() {
		if issue.Code() == schema.E_IMPORT_RESOLVE && strings.Contains(issue.Message(), backslashRule) {
			named = true
		}
	}
	assert.True(t, named, "the refusal did not name the separator rule: %v", res)
}

func TestImportPath_ModuleStyleRequiresAModuleRoot(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"/main.yammm": []byte("schema \"main\"\n\nimport \"lib/common\" as c\n\ntype T {\n\tid String primary\n}\n"),
	}
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "/main.yammm", schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "a module-style import resolved with no module root")
	var got []string
	named := false
	for issue := range res.Issues() {
		got = append(got, issue.Code().String()+": "+issue.Message())
		if issue.Code() == schema.E_IMPORT_RESOLVE && strings.Contains(issue.Message(), "module-style imports require a module root") {
			named = true
		}
	}
	assert.True(t, named, "no E_IMPORT_RESOLVE naming the module-root requirement; got %q", got)
}

func writeImportRows(t *testing.T, root string, names ...string) {
	t.Helper()
	for i, name := range names {
		p := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		body := "schema \"dep" + strconv.Itoa(i) + "\"\n\ntype Dep {\n\tid String primary\n}\n"
		writeHostPathFile(t, p, body)
	}
}

// The dotfile or the sibling file the extension rule would reach is present.
func TestImportPath_APathNamingNoFileIsRefused(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	rows := []struct{ name, entry, importPath string }{
		{"empty", "main.yammm", ""},
		{"the importer's directory", "main.yammm", "./"},
		{"the importer's directory under the root", "sub/main.yammm", "./"},
		{"a parent directory", "sub/deep/main.yammm", "../"},
		{"a bare dot", "main.yammm", "."},
		{"a bare dot dot", "main.yammm", ".."},
		{"a dot segment last", "sub/main.yammm", "./a/."},
		{"a dot dot segment last", "sub/main.yammm", "./a/.."},
		{"a module-style dot dot segment last", "main.yammm", "a/.."},
		{"a path of one separator", "main.yammm", "/"},
		{"a path of separators", "main.yammm", "//"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeImportRows(t, root, ".yammm", "..yammm", "...yammm", "sub.yammm", "sub/a.yammm", "sub/deep.yammm", "a.yammm", "a/...yammm", "sub/a/...yammm", "sub/a/..yammm")
			entry := filepath.Join(root, filepath.FromSlash(row.entry))
			writeHostPathFile(t, entry, mainImporting(row.importPath))

			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "import %q loaded", row.importPath)
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
			for issue := range res.Issues() {
				assert.Contains(t, issue.Message(), "ends in none", "the file-name rule")
			}
		})
	}
}

// The path ends in no file name, so it is refused whatever the disk holds beside it.
func TestImportPath_ATrailingSeparatorNamesNoFile(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	for _, importPath := range []string{"sub/b/", "sub/b//", "sub/b.yammm/", "./sub/b/", "./sub/b//", "./sub/b.yammm/"} {
		t.Run(importPath, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeHostPathFile(t, filepath.Join(root, "sub", "b.yammm"), "schema \"want\"\n")
			writeHostPathFile(t, filepath.Join(root, "sub", "b", ".yammm"), "schema \"dotfile\"\n")
			main := mainImporting(importPath)
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, main)

			for name, load := range map[string]func(warn func(diagnostic.Issue)) (schema.Schema, error){
				"Load": func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
				},
				"in memory": func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					sources := map[string][]byte{"main.yammm": []byte(main), "sub/b.yammm": []byte("schema \"want\"\n")}
					return schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm", schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
				},
			} {
				s, res := diagnostictest.Capture(t, load)
				require.True(t, s.IsZero(), "%s: import %q loaded", name, importPath)
				wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
				for issue := range res.Issues() {
					assert.Equal(t, 3, issue.Span().Start.Line, "%s: import %q is refused at its declaration", name, importPath)
					assert.Contains(t, issue.Message(), "ends in none", "%s %q", name, importPath)
				}
			}
		})
	}
}

func TestLoadSources_APathOfSeparatorsBindsNoSourceKey(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, importPath := range []string{"/", "//", "///"} {
		sources := map[string][]byte{
			"main.yammm": []byte(mainImporting(importPath)),
			"/.yammm":    []byte("schema \"absolute\"\n"),
		}
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm", schema.WithModuleRoot(root), schema.WithWarnings(warn))
		})
		require.True(t, s.IsZero(), "import %q loaded", importPath)
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
	}
}

// A relative path spelling the module root or an ancestor names the file beside that directory, above the
// root.
func TestImportPath_SpellingTheRootEscapes(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	rows := []struct{ name, importPath string }{
		{"the root", "../z"},
		{"an ancestor of the root", "../../base"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			base := filepath.Join(t.TempDir(), "base")
			root := filepath.Join(base, "z")
			writeImportRows(t, base, "z.yammm", "../base.yammm", "z/..yammm", "z/...yammm")
			entry := filepath.Join(root, "m.yammm")
			writeHostPathFile(t, entry, mainImporting(row.importPath))

			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "import %q loaded", row.importPath)
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_PATH_ESCAPE: 1})
		})
	}
}

// A load from memory looks imports up by key.
func TestSyntheticImportPath_APathNamingNoFileIsRefused(t *testing.T) {
	t.Parallel()
	for _, importPath := range []string{"", "./", "../", ".", "..", "./a/..", "/", "//"} {
		t.Run(importPath, func(t *testing.T) {
			t.Parallel()
			sources := map[string][]byte{
				"sub/m.yammm": []byte(mainImporting(importPath)),
				"sub.yammm":   []byte("schema \"dep\"\n"),
				"..yammm":     []byte("schema \"dot\"\n"),
				".yammm":      []byte("schema \"empty\"\n"),
			}
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, "sub/m.yammm", schema.WithSyntheticRoot("test://r"), schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "import %q loaded", importPath)
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
		})
	}
}

// Windows answers the open as a missing path, so the loader judges the first element above it that exists.
func TestImportPath_UnderARegularFileIsNotADirectory(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	for _, importPath := range []string{"./plain/dep", "plain/dep", "./plain/deeper/dep"} {
		t.Run(importPath, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeHostPathFile(t, filepath.Join(root, "plain"), "not a directory\n")
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, mainImporting(importPath))
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			var got []string
			found := false
			for issue := range res.Issues() {
				got = append(got, issue.Code().String()+": "+issue.Message())
				found = found || issue.Code() == schema.E_IMPORT_RESOLVE && strings.Contains(issue.Message(), ".yammm\": not a directory;")
			}
			assert.True(t, found, "import %q under a regular file: got %q; want an E_IMPORT_RESOLVE whose open reads \"not a directory\"", importPath, got)
		})
	}
}

// A derived alias would draw a duplicate-alias report beside the refusal.
func TestLoad_APathThatNamesNoFileDerivesNoAlias(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		imports []string
		refused int
	}{
		"two ending in a separator":                  {[]string{"./a/", "./b/"}, 2},
		"two ending in a dot-dot segment":            {[]string{"./a/..", "./b/.."}, 2},
		"one beside the alias it would have derived": {[]string{"./n", "./a/"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var b strings.Builder
			b.WriteString("schema \"main\"\n\n")
			for _, p := range row.imports {
				b.WriteString("import \"" + p + "\"\n")
			}
			b.WriteString("\ntype M {\n\tid String primary\n}\n")
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, b.String())
			for _, f := range []string{"a.yammm", "b.yammm", "n.yammm"} {
				writeHostPathFile(t, filepath.Join(dir, f), "schema \""+strings.TrimSuffix(f, ".yammm")+"\"\n")
			}
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
			})
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: row.refused})
			for issue := range res.Issues() {
				for _, d := range issue.Details() {
					if d.Key == diagnostic.DetailKeyAlias {
						assert.NotEmpty(t, d.Value, "%s carries an empty alias detail", issue.Code())
					}
				}
			}
		})
	}
	t.Run("where no import is taken", func(t *testing.T) {
		t.Parallel()
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadString(t.Context(), "schema \"main\"\n\nimport \"./a/\"\nimport \"./b/\"\n\ntype M {\n\tid String primary\n}\n", "main", schema.WithWarnings(warn))
		})
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_NOT_ALLOWED: 1})
	})
}

const (
	controlRule = "an import path holds no control character"
	charRule    = `an import path holds none of the characters : * ? " < > |, which Windows refuses in a file name`
	endRule     = `an import path element ends in neither "." nor a space, which Windows drops from a file name`
	deviceRule  = `an import path element is not a Windows device name (CON, PRN, AUX, NUL, COM or LPT and a digit 1 to 9 or a superscript ¹, ² or ³, CONIN$ or CONOUT$), whatever follows its first "."`
)

// elementRuleRows are import paths, each written as a yammm string literal's content, that name another file
// or none on some host, and the rule each draws.
var elementRuleRows = []struct {
	name, literal, rule string
}{
	{"NUL", `./a\0b`, controlRule},
	{"a control byte", `./a\x01b`, controlRule},
	{"a newline", `./a\nb`, controlRule},
	{"the last C0 control", `./a\x1fb`, controlRule},
	{"a backslash before a control", `./a\\b\x01`, backslashRule},
	{"DEL", `./a\x7fb`, controlRule},
	{"NEL, a C1 control", `./a\u0085b`, controlRule},
	{"a colon", `./a:b`, charRule},
	{"an asterisk", `./a*b`, charRule},
	{"a question mark", `./a?b`, charRule},
	{"a double quote", `./a\"b`, charRule},
	{"a less-than sign", `./a<b`, charRule},
	{"a greater-than sign", `./a>b`, charRule},
	{"a vertical bar", `./a|b`, charRule},
	{"a colon in a path that names no file", `./a:/`, charRule},
	{"a directory ending in a dot", `./dir./x`, endRule + `: "dir."`},
	{"a directory ending in a space", `./dir /x`, endRule},
	{"a module-style directory ending in a dot", `lib./x`, endRule},
	{"CON", `./con`, deviceRule},
	{"CON with an extension", `./CON.txt`, deviceRule},
	{"CON with a space before its dot", `./con .types`, deviceRule},
	{"NUL with spaces before its dot, as a directory", `./nul  .x/y`, deviceRule},
	{"AUX with the extension", `./aux.yammm`, deviceRule},
	{"NUL as a directory", `./Nul/x`, `whatever follows its first ".": "Nul"`},
	{"PRN", `prn`, deviceRule},
	{"COM1", `./com1`, deviceRule},
	{"LPT9", `./LPT9`, deviceRule},
	{"COM5", `./COM5`, deviceRule},
	{"LPT5", `./lpt5.x`, deviceRule},
	{"COM with a superscript two", "./com²", deviceRule},
	{"COM with a superscript one", "./com¹", deviceRule},
	{"LPT with a superscript three", "./lpt³", deviceRule},
	{"CONIN$", `./conin$`, deviceRule},
	{"CONOUT$", `./CONOUT$.x`, deviceRule},
}

func TestImportPath_TheWindowsElementRuleHoldsOnEveryHost(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)
	for _, row := range elementRuleRows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			text := mainImporting(row.literal)

			root := t.TempDir()
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, text)
			_, onDisk := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			requireOneRefusal(t, "a module root on disk", onDisk, row.rule)

			_, synthetic := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"main.yammm": []byte(text)}, "main.yammm",
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			requireOneRefusal(t, "a synthetic root", synthetic, row.rule)
		})
	}
}

func requireOneRefusal(t *testing.T, where string, res diagnostic.Result, rule string) {
	t.Helper()
	issues := slices.Collect(res.Issues())
	if assert.Len(t, issues, 1, "under %s: %s", where, res) {
		assert.Equal(t, schema.E_IMPORT_RESOLVE, issues[0].Code(), where)
		assert.Contains(t, issues[0].Message(), rule, where)
	}
}

// Windows takes these names. The extension rule follows a last element ending in a dot or a space with
// ".yammm".
func TestImportPath_ElementsTheRuleLeavesLoad(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"console", "com0", "lpt0", "com10", "lpt", "auxiliary.v2", ".hidden", "a..b", "nulls", "x.", "x ", "a.yammm."} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dep := []byte(depSchema)
			main := []byte("schema \"main\"\n\nimport \"./" + name + "\" as d\n\ntype T {\n\tid String primary\n\t--> USES (one) d.D\n}\n")
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{name + ".yammm": dep, "main.yammm": main}, "main.yammm",
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			assert.False(t, s.IsZero(), "import %q was refused: %v", name, diagnostictest.Err(res))
		})
	}
}

const mainImportHead = "schema \"main\"\n\nimport \""

// No root takes a path refused on its text, so a defaulted root's message offers no wider one.
func TestImportPath_ARefusedPathDerivesNoAlias(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)
	for _, pair := range [][2]string{{"./x/nul", "./y/nul"}, {"./a:x/lib", "./b:x/lib"}, {"./x./lib", "./y./lib"}, {"./nul", "./nul"}, {"x/nul", "y/nul"}, {"a:x/lib", "b:x/lib"}} {
		t.Run(pair[0], func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, mainImportHead+pair[0]+"\"\nimport \""+pair[1]+"\"\n")
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			var got []string
			for issue := range res.Issues() {
				got = append(got, issue.Code().String()+": "+issue.Message())
				assert.Equal(t, schema.E_IMPORT_RESOLVE, issue.Code(), got[len(got)-1])
				assert.NotContains(t, issue.Message(), "would widen", got[len(got)-1])
			}
			assert.Len(t, got, 2)
		})
	}
}

// The refusal is E_IMPORT_RESOLVE at the declaration, never a Fatal read failure.
func TestImportPath_ANameLongerThanTheHostAllowsNamesNoFile(t *testing.T) {
	t.Parallel()
	long := "./" + strings.Repeat("n", 300)
	text := mainImporting(long)
	root := t.TempDir()
	entry := filepath.Join(root, "main.yammm")
	writeHostPathFile(t, entry, text)

	_, rooted := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	requireOneRefusal(t, "a module root", rooted, "not found")

	_, rootless := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{entry: []byte(text)}, entry, schema.WithWarnings(warn))
	})
	for issue := range rootless.Issues() {
		assert.NotEqual(t, diagnostic.Fatal, issue.Severity(), issue.Message())
		assert.NotEqual(t, schema.E_LOAD_IO_FAILURE, issue.Code(), issue.Message())
	}
}

// The alias claims no slot, so one that another declaration holds keeps its binding in either order. A
// reference through it to a type the import lacks is then E_UNKNOWN_TYPE.
func TestImportPath_AReferenceThroughARefusedPathsAliasDefers(t *testing.T) {
	t.Parallel()
	const aExtendsMissing = "type A extends nul.Missing {\n\tid String primary\n}\n"
	schematest.RequireNoModuleRoot(t)
	codes := func(res diagnostic.Result) map[diagnostic.Code]int {
		got := make(map[diagnostic.Code]int)
		for issue := range res.Issues() {
			got[issue.Code()]++
		}
		return got
	}
	tests := []struct {
		name, imports, body string
		want                map[diagnostic.Code]int
	}{
		{"a supertype", "import \"./con\"\n", "type A extends con.B {\n\tid String primary\n}\n", map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1}},
		{"a property's datatype", "import \"./x/nul\"\n", "type A {\n\tid String primary\n\tc nul.Code\n}\n", map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1}},
		{
			"an alias held before", "import \"./dep\" as nul\nimport \"./x/nul\"\n", aExtendsMissing,
			map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1, schema.E_UNKNOWN_TYPE: 1},
		},
		{
			"an alias held after", "import \"./x/nul\"\nimport \"./dep\" as nul\n", aExtendsMissing,
			map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1, schema.E_UNKNOWN_TYPE: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, "dep.yammm"), []byte(depSchema), 0o600))
			text := "schema \"main\"\n\n" + tt.imports + "\n" + tt.body
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, text)
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			assert.Equal(t, tt.want, codes(res), "Load")
		})
	}
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), "schema \"main\"\n\nimport \"./con\"\n\ntype A extends con.B {\n\tid String primary\n}\n", "main.yammm", schema.WithWarnings(warn))
	})
	assert.Equal(t, map[diagnostic.Code]int{schema.E_IMPORT_NOT_ALLOWED: 1}, codes(res), "LoadString")
}

var importEntry = testdataSchema("parts_entry")

var importedPart = testdataSchema("parts")

// A bare candidate would compile a file literally named "parts", of any content, against the extension rule
// docs/SPEC.md states.
func TestImportFile_ExtensionlessFileIsNotAnImport(t *testing.T) {
	dir := writeSchemaDir(t, map[string]string{
		"entry.yammm": importEntry,
		"parts":       importedPart,
	})

	_, err := schema.Load(t.Context(), filepath.Join(dir, "entry.yammm"))
	require.Error(t, err, "a file named \"parts\" resolved an import written as \"./parts\"")
}

func TestImportFile_SuffixedFileStillResolves(t *testing.T) {
	dir := writeSchemaDir(t, map[string]string{
		"entry.yammm": importEntry,
		"parts.yammm": importedPart,
	})

	_, err := schema.Load(t.Context(), filepath.Join(dir, "entry.yammm"))
	assert.NoError(t, err, "an extensionless import did not resolve its .yammm file")
}

func TestImportFile_ExplicitSuffixIsUnchanged(t *testing.T) {
	dir := writeSchemaDir(t, map[string]string{
		"entry.yammm": strings.Replace(importEntry, `"./parts"`, `"./parts.yammm"`, 1),
		"parts.yammm": importedPart,
	})

	_, err := schema.Load(t.Context(), filepath.Join(dir, "entry.yammm"))
	assert.NoError(t, err, "an explicit .yammm import did not resolve")
}

var sandboxedZone = testdataSchema("zone")

// importerOf returns a schema named name that imports each path and relates a type to the type each import
// must supply.
func importerOf(name string, imports ...[2]string) string {
	var b strings.Builder
	b.WriteString("schema \"" + name + "\"\n\n")
	for i, imp := range imports {
		b.WriteString("import \"" + imp[0] + "\" as i" + string(rune('a'+i)) + "\n")
	}
	b.WriteString("\ntype Site" + name + " {\n\tid String primary\n")
	for i, imp := range imports {
		b.WriteString("\t--> IN_" + string(rune('A'+i)) + " (one) i" + string(rune('a'+i)) + "." + imp[1] + "\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// sandboxTree writes files under a new directory and returns the directory as the kernel spells it. A key
// ending in "->" names a symbolic link to the value, with "<B>" standing for the directory.
func sandboxTree(t *testing.T, files map[string]string) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		content := files[name]
		link, isLink := strings.CutSuffix(name, "->")
		p := filepath.Join(base, filepath.FromSlash(link))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		if !isLink {
			require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
			continue
		}
		target := strings.ReplaceAll(content, "<B>", base)
		if err := os.Symlink(filepath.FromSlash(target), p); err != nil {
			t.Skipf("the host makes no symbolic link: %v", err)
		}
	}
	return base
}

// wantEscapeAlone fails unless the load returned no schema and an E_PATH_ESCAPE, and none of the codes in
// refused.
func wantEscapeAlone(t *testing.T, s schema.Schema, res diagnostic.Result, refused ...diagnostic.Code) {
	t.Helper()
	require.True(t, s.IsZero(), "schema loaded = %v, codes = %v; want no schema and E_PATH_ESCAPE", !s.IsZero(), issueCodes(res))
	require.True(t, res.HasCode(schema.E_PATH_ESCAPE), "schema loaded = %v, codes = %v; want no schema and E_PATH_ESCAPE", !s.IsZero(), issueCodes(res))
	for _, code := range refused {
		assert.False(t, res.HasCode(code), "codes = %v; an import the sandbox refuses draws no %s", issueCodes(res), code)
	}
}

// The load reaches the link's file by its own path too, before the link or after it.
func TestLoad_ALinkTheSandboxRefusesIsRefusedInEitherOrder(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, link, target, viaLink, direct string
		marker                              bool
	}{
		{"an absolute link to a file", "r/abs.yammm->", "<B>/r/real/dep.yammm", "./abs", "./real/dep", false},
		{"a relative link that leaves the root and comes back", "r/re.yammm->", "../r/real/dep.yammm", "./re", "./real/dep", false},
		{"a module-style import through an absolute directory link", "r/vendor->", "<B>/r/real", "vendor/dep", "real/dep", true},
	}
	for _, row := range rows {
		for _, linkFirst := range []bool{false, true} {
			name := row.name + ", the file first"
			if linkFirst {
				name = row.name + ", the link first"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				imports := [][2]string{{row.direct, "Zone"}, {"./mid", "Sitemid"}}
				if linkFirst {
					slices.Reverse(imports)
				}
				files := map[string]string{
					"r/main.yammm":     importerOf("main", imports...),
					"r/mid.yammm":      importerOf("mid", [2]string{row.viaLink, "Zone"}),
					"r/real/dep.yammm": sandboxedZone,
					row.link:           row.target,
				}
				if row.marker {
					files["r/yammm.mod"] = ""
				}
				base := sandboxTree(t, files)
				s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), filepath.Join(base, "r", "main.yammm"), schema.WithWarnings(warn))
				})
				wantEscapeAlone(t, s, res)
			})
		}
	}
}

// The load holds the link's target before the link is imported: still loading, failed to compile, or already
// imported by the same file.
func TestLoad_ARefusedLinkIsAnEscapeWhateverTheLoadHolds(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name    string
		files   map[string]string
		entry   string
		root    string
		refused []diagnostic.Code
	}{
		{"the entry, still loading", map[string]string{
			"e/main.yammm":   importerOf("main", [2]string{"m", "Sitem"}),
			"r/m.yammm":      importerOf("m", [2]string{"./back", "Sitemain"}),
			"r/back.yammm->": "../e/main.yammm",
		}, "e/main.yammm", "r", []diagnostic.Code{schema.E_IMPORT_CYCLE}},
		{"a source whose compile failed", map[string]string{
			"r/main.yammm":     importerOf("main", [2]string{"./real/dep", "Zone"}, [2]string{"./mid", "Sitemid"}),
			"r/mid.yammm":      importerOf("mid", [2]string{"./abs", "Zone"}),
			"r/real/dep.yammm": "schema \"dep\"\n\ntype Zone {\n\tcode Nope primary\n}\n",
			"r/abs.yammm->":    "<B>/r/real/dep.yammm",
		}, "r/main.yammm", "", nil},
		{"a source the same file imports by its own path", map[string]string{
			"r/main.yammm":     importerOf("main", [2]string{"./real/dep", "Zone"}, [2]string{"./abs", "Zone"}),
			"r/real/dep.yammm": sandboxedZone,
			"r/abs.yammm->":    "<B>/r/real/dep.yammm",
		}, "r/main.yammm", "", []diagnostic.Code{schema.E_DUPLICATE_IMPORT}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			base := sandboxTree(t, row.files)
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				opts := []schema.Option{schema.WithWarnings(warn)}
				if row.root != "" {
					opts = append(opts, schema.WithModuleRoot(filepath.Join(base, row.root)))
				}
				return schema.Load(t.Context(), filepath.Join(base, filepath.FromSlash(row.entry)), opts...)
			})
			wantEscapeAlone(t, s, res, row.refused...)
		})
	}
}

// The row that names an absolute path inside the root is refused as the sandbox refuses every absolute path.
func TestLoadSourcesWithEntry_ASourceOutsideTheRootSatisfiesNoImport(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, importPath, key string
		files                 map[string]string
	}{
		{"through a directory link that leaves the root", "./lnk/dep", "outside/dep.yammm", map[string]string{"r/lnk->": "../outside", "outside/keep": ""}},
		{"through a file link that leaves the root", "./lnk", "outside/dep.yammm", map[string]string{"r/lnk.yammm->": "../outside/dep.yammm", "outside/keep": ""}},
		{"through a link whose target is on disk", "./lnk/dep", "outside/dep.yammm", map[string]string{"r/lnk->": "../outside", "outside/dep.yammm": "schema \"ondisk\"\n"}},
		{"by climbing out of the root", "../outside/dep", "outside/dep.yammm", map[string]string{"r/keep": ""}},
		{"by climbing out of a root that is not on disk", "../outside/dep", "outside/dep.yammm", map[string]string{"keep": ""}},
	}
	for _, row := range rows {
		for _, sourcesOnly := range []bool{false, true} {
			name := row.name
			if sourcesOnly {
				name += ", sources only"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				base := sandboxTree(t, row.files)
				root := filepath.Join(base, "r")
				entry := filepath.Join(root, "main.yammm")
				sources := map[string][]byte{
					entry: []byte(importerOf("main", [2]string{row.importPath, "Zone"})),
					filepath.Join(base, filepath.FromSlash(row.key)): []byte(sandboxedZone),
				}
				s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.LoadSourcesWithEntry(t.Context(), sources, entry,
						schema.WithModuleRoot(root), schema.WithSourcesOnly(sourcesOnly), schema.WithWarnings(warn))
				})
				wantEscapeAlone(t, s, res)
			})
		}
	}
}

// The source binds from memory whether or not a file is at its path, and under a root that is not on disk at
// all.
func TestLoadSourcesWithEntry_ASourceUnderTheRootSatisfiesAnImport(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, importPath, key string
		files                 map[string]string
	}{
		{"no file at its path", "./lib/dep", "r/lib/dep.yammm", map[string]string{"r/keep": ""}},
		{"a file at its path holding other bytes", "./lib/dep", "r/lib/dep.yammm", map[string]string{"r/lib/dep.yammm": "schema \"ondisk\"\n"}},
		{"through a link that stays in the root", "./lnk/dep", "r/lib/dep.yammm", map[string]string{"r/lnk->": "lib", "r/lib/keep": ""}},
		{"module-style, no file at its path", "lib/dep", "r/lib/dep.yammm", map[string]string{"r/keep": ""}},
		{"under a root that is not on disk", "./lib/dep", "r/lib/dep.yammm", map[string]string{"keep": ""}},
	}
	for _, row := range rows {
		for _, sourcesOnly := range []bool{false, true} {
			name := row.name
			if sourcesOnly {
				name += ", sources only"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				base := sandboxTree(t, row.files)
				root := filepath.Join(base, "r")
				entry := filepath.Join(root, "main.yammm")
				sources := map[string][]byte{
					entry: []byte(importerOf("main", [2]string{row.importPath, "Zone"})),
					filepath.Join(base, filepath.FromSlash(row.key)): []byte(sandboxedZone),
				}
				s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.LoadSourcesWithEntry(t.Context(), sources, entry,
						schema.WithModuleRoot(root), schema.WithSourcesOnly(sourcesOnly), schema.WithWarnings(warn))
				})
				require.False(t, s.IsZero(), "import %q drew %v; want it bound from memory", row.importPath, issueCodes(res))
				require.Zero(t, res.Len(), "%q %v", row.importPath, issueCodes(res))
			})
		}
	}
}

// An import's text is judged against the importer's place under the root, as os.Root and a synthetic root
// judge it.
func TestLoad_AnImportThatClimbsOutOfTheRootAndBackLeavesIt(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct{ importer, path string }{
		"from the root's top":   {"r/main.yammm", "../r/dep"},
		"from a subdirectory":   {"r/a/main.yammm", "../../r/dep"},
		"module-style, by text": {"r/main.yammm", "a/../../r/dep"},
	} {
		for _, how := range []string{"defaulted", "explicit", "sources only", "not on disk"} {
			t.Run(name+", "+how, func(t *testing.T) {
				t.Parallel()
				base := sandboxTree(t, map[string]string{
					row.importer:  importerOf("main", [2]string{row.path, "Zone"}),
					"r/dep.yammm": sandboxedZone,
					"r/yammm.mod": "",
				})
				root := filepath.Join(base, "r")
				entry := filepath.Join(base, filepath.FromSlash(row.importer))
				s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					switch how {
					case "defaulted":
						return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
					case "explicit":
						return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
					}
					sources := map[string][]byte{
						entry:                            []byte(importerOf("main", [2]string{row.path, "Zone"})),
						filepath.Join(root, "dep.yammm"): []byte(sandboxedZone),
					}
					if how == "not on disk" {
						root = filepath.Join(base, "gone", "r")
						sources = map[string][]byte{
							filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(row.importer, "r/"))): sources[entry],
							filepath.Join(root, "dep.yammm"):                                                []byte(sandboxedZone),
						}
						entry = filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(row.importer, "r/")))
					}
					return schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(root),
						schema.WithSourcesOnly(how == "sources only"), schema.WithWarnings(warn))
				})
				wantEscapeAlone(t, s, res)
			})
		}
	}
}

func TestLoadSourcesWithEntry_AMissUnderARootNotOnDiskSaysSo(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "gone", "r")
	entry := filepath.Join(root, "main.yammm")
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
			entry: []byte(importerOf("main", [2]string{"./dep", "Zone"})),
		}, entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "the import loaded")
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
	for issue := range res.Issues() {
		assert.Contains(t, issue.Message(), "the module root is not on disk")
	}
}

type issueSite struct {
	Code   string
	Source string
	Line   int
}

func sortIssueSites(sites []issueSite) {
	slices.SortFunc(sites, func(a, b issueSite) int {
		return cmp.Or(
			cmp.Compare(a.Source, b.Source),
			cmp.Compare(a.Line, b.Line),
			cmp.Compare(a.Code, b.Code),
		)
	})
}

// The table holds every diagnostic the load reports. A cycle through another file adds only that file's
// E_UPSTREAM_FAIL, and a second declaration of a cyclic file only its E_DUPLICATE_IMPORT.
func TestImportCycle_ReportedOnTheClosingImport(t *testing.T) {
	t.Parallel()
	const aAHead = "schema \"a\"\n\nimport \"./b\" as b\n\ntype A {\n\tid String primary\n\t--> USES (one) b.B\n}\n"
	schematest.RequireNoModuleRoot(t)

	type site struct {
		code diagnostic.Code
		file string
		line int
	}
	rows := []struct {
		name  string
		files map[string]string
		entry string
		want  []site
	}{
		{
			name: "a two-file cycle is reported on the second file's import",
			files: map[string]string{
				"a.yammm": aAHead,
				"b.yammm": "schema \"b\"\n\nimport \"./a\" as a\n\ntype B {\n\tid String primary\n\t--> USES (one) a.A\n}\n",
			},
			entry: "a.yammm",
			want: []site{
				{schema.E_UPSTREAM_FAIL, "a.yammm", 3},
				{schema.E_IMPORT_CYCLE, "b.yammm", 3},
			},
		},
		{
			name: "a self-import is reported on its declaration",
			files: map[string]string{
				"s.yammm": "schema \"s\"\n\nimport \"./s\" as s\n\ntype S {\n\tid String primary\n\t--> USES (one) s.S\n}\n",
			},
			entry: "s.yammm",
			want: []site{
				{schema.E_IMPORT_CYCLE, "s.yammm", 3},
			},
		},
		{
			name: "a second declaration of a cyclic file is a duplicate import",
			files: map[string]string{
				"a.yammm": aAHead,
				"b.yammm": "schema \"b\"\n\nimport \"./a\" as a\nimport \"./a.yammm\" as a2\n\ntype B {\n\tid String primary\n\t--> USES (one) a.A\n}\n",
			},
			entry: "a.yammm",
			want: []site{
				{schema.E_UPSTREAM_FAIL, "a.yammm", 3},
				{schema.E_IMPORT_CYCLE, "b.yammm", 3},
				{schema.E_DUPLICATE_IMPORT, "b.yammm", 4},
			},
		},
		{
			name: "a second declaration of a self-import is a duplicate import",
			files: map[string]string{
				"t.yammm": "schema \"t\"\n\nimport \"./t\" as t\nimport \"./t.yammm\" as t2\n\ntype T {\n\tid String primary\n\t--> USES (one) t.T\n}\n",
			},
			entry: "t.yammm",
			want: []site{
				{schema.E_IMPORT_CYCLE, "t.yammm", 3},
				{schema.E_DUPLICATE_IMPORT, "t.yammm", 4},
			},
		},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for name, content := range row.files {
				writeHostPathFile(t, filepath.Join(root, name), content)
			}

			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), filepath.Join(root, row.entry), schema.WithWarnings(warn))
			})

			fileID := func(name string) location.SourceID {
				id, err := location.SourceIDFromPath(canonicalPath(t, filepath.Join(root, name)))
				require.NoError(t, err)
				return id
			}
			want := make([]issueSite, 0, len(row.want))
			for _, w := range row.want {
				want = append(want, issueSite{Code: w.code.String(), Source: fileID(w.file).String(), Line: w.line})
			}
			var got []issueSite
			for issue := range res.Issues() {
				got = append(got, issueSite{Code: issue.Code().String(), Source: issue.Span().Source.String(), Line: issue.Span().Start.Line})
				if issue.Code() != schema.E_IMPORT_CYCLE {
					continue
				}
				assert.NotContains(t, issue.Message(), "would widen")
				for name := range row.files {
					assert.NotContains(t, issue.Message(), name, "E_IMPORT_CYCLE names a source file")
				}
			}
			sortIssueSites(want)
			sortIssueSites(got)
			yammmtest.Diff(t, want, got)
		})
	}
}

func loadCodes(t *testing.T, load func(warn func(diagnostic.Issue)) (schema.Schema, error)) []string {
	t.Helper()
	_, result := diagnostictest.Capture(t, load)
	var codes []string
	for iss := range result.Issues() {
		codes = append(codes, iss.Code().String())
	}
	slices.Sort(codes)
	return codes
}

// An import whose "as" clause does not parse is still a declaration of its path: the file is loaded and
// judged, but the import declares no alias, written or derived.
func TestLoad_AnImportWithARefusedAliasIsJudgedByItsPath(t *testing.T) {
	t.Parallel()
	a := aThingSchema
	tests := map[string]struct {
		imports string
		target  string
		want    []string
	}{
		"the file imported again": {
			imports: duplicateImportUnaliased,
			target:  "a.Thing",
			want:    []string{"E_DUPLICATE_IMPORT", "E_SYNTAX"},
		},
		"the file imported again under a refused alias": {
			imports: duplicateImportAliased,
			target:  "x.Thing",
			want:    []string{"E_DUPLICATE_IMPORT", "E_SYNTAX"},
		},
		"a file that does not exist": {
			imports: "import \"./nope\" as one\n",
			target:  "T",
			want:    []string{"E_IMPORT_RESOLVE", "E_SYNTAX"},
		},
		"a reference through the alias the path would derive": {
			imports: "import \"./a\" as\n",
			target:  "a.Thing",
			want:    []string{"E_SYNTAX", "E_UNKNOWN_TYPE"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			main := "schema \"main\"\n" + tt.imports + "\ntype T {\n\tid String primary\n\t--> HAS (one) " + tt.target + "\n}\n"
			dir := writeSchemaDir(t, map[string]string{"a.yammm": a, "main.yammm": main, "yammm.mod": ""})
			got := loadCodes(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithWarnings(warn))
			})
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestLoadString_AnImportWithARefusedAliasIsCounted(t *testing.T) {
	t.Parallel()
	source := "schema \"s\"\nimport \"./a\" as one\n\ntype T {\n\tid String primary\n}\n"
	got := loadCodes(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), source, "s.yammm", schema.WithWarnings(warn))
	})
	assert.Equal(t, []string{"E_IMPORT_NOT_ALLOWED", "E_SYNTAX"}, got)
}

// The refusal of imports counts the declaration, and the path's own diagnostic stands beside it.
func TestLoadString_AnImportWithNoPathValueIsStillADeclaration(t *testing.T) {
	t.Parallel()
	const (
		notAllowed = "E_IMPORT_NOT_ALLOWED import declarations are not allowed in this context"
		rawByte    = "E_SYNTAX invalid UTF-8 encoding"
		badEscape  = "E_SYNTAX invalid import path: unquote string: the value its escapes write is not valid UTF-8"
		noEscape   = "E_SYNTAX invalid import path: unquote string: invalid syntax"
	)
	paths := map[string]struct{ literal, own string }{
		"a raw invalid byte":          {"\"./\xff\"", rawByte},
		"an escape that is not UTF-8": {`"./d\xff"`, badEscape},
		"a malformed escape":          {`"./d\xZZ"`, noEscape},
	}
	for name, path := range paths {
		for _, alias := range []string{"", " as d"} {
			for count := 1; count <= 2; count++ {
				t.Run(name+alias+strings.Repeat(", twice", count-1), func(t *testing.T) {
					t.Parallel()
					var imports strings.Builder
					for i := range count {
						imports.WriteString("import " + path.literal)
						if alias != "" {
							imports.WriteString(alias + strconv.Itoa(i))
						}
						imports.WriteString("\n")
					}
					source := "schema \"s\"\n" + imports.String() + typeT
					_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
						return schema.LoadString(context.Background(), source, "s.yammm", schema.WithWarnings(warn))
					})
					var got []string
					counted := ""
					for iss := range result.Issues() {
						got = append(got, iss.Code().String()+" "+iss.Message())
						if iss.Code() == schema.E_IMPORT_NOT_ALLOWED {
							assert.Equal(t, 2, iss.Span().Start.Line, "the refusal is at the first import declaration")
							for _, d := range iss.Details() {
								if d.Key == diagnostic.DetailKeyImportCount {
									counted = d.Value
								}
							}
						}
					}
					want := []string{notAllowed}
					for range count {
						want = append(want, path.own)
					}
					slices.Sort(got)
					slices.Sort(want)
					assert.Equal(t, want, got)
					assert.Equal(t, strconv.Itoa(count), counted)
				})
			}
		}
	}
}

// The two imports name nothing a reference could use.
func TestLoad_ImportsWithNoPathValueAndNoAliasDrawTheirOwnDiagnosticsAlone(t *testing.T) {
	t.Parallel()
	source := "schema \"s\"\nimport \"./\xff\"\nimport \"./\xfe\"\ntype T {\n\tid String primary\n}\n"
	got := loadIssues(t, source, nil)
	assert.Equal(t, []string{invalidUTF8, invalidUTF8}, got)
}

func TestLoad_ARefusedImportsAliasIsStillDeclared(t *testing.T) {
	t.Parallel()
	source := "schema \"s\"\nimport \"./\xff\" as b\nimport \"./\xfe\" as b\ntype T {\n\tid String primary\n}\n"
	got := loadIssues(t, source, nil)
	duplicates := 0
	for _, issue := range got {
		if strings.HasPrefix(issue, "E_DUPLICATE_IMPORT ") {
			duplicates++
		}
	}
	assert.Equal(t, 1, duplicates, "one E_DUPLICATE_IMPORT beside the two bytes' diagnostics: %q", got)
	assert.Len(t, got, 3, "the two bytes' diagnostics and one E_DUPLICATE_IMPORT")
}

// The import is still a declaration of its path: the file is loaded and judged, but the import declares no
// alias.
func TestLoad_AnImportWhoseDerivedAliasIsReservedIsJudgedByItsPath(t *testing.T) {
	t.Parallel()
	const thing = "schema \"t\"\n\ntype Thing {\n\tid String primary\n}\n"
	tests := map[string]struct {
		imports string
		want    []string
	}{
		"the file alone": {
			imports: "import \"./type\"\n",
			want:    []string{"E_INVALID_ALIAS"},
		},
		"the file imported again": {
			imports: "import \"./type\"\nimport \"./type\" as t\n",
			want:    []string{"E_DUPLICATE_IMPORT", "E_INVALID_ALIAS"},
		},
		"a file that does not exist": {
			imports: "import \"./schema\"\n",
			want:    []string{"E_IMPORT_RESOLVE", "E_INVALID_ALIAS"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			main := "schema \"main\"\n" + tt.imports + "\n" + typeT
			dir := writeSchemaDir(t, map[string]string{"type.yammm": thing, "main.yammm": main, "yammm.mod": ""})
			got := loadCodes(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithWarnings(warn))
			})
			assert.Equal(t, tt.want, got)
		})
	}
}

// The types table of a .ys file and StructuralHash are keyed on the schema name, so a closure holds each name
// once.
func TestLoad_SchemaNameCollisionNamesBothSources(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	body := func(prop string) string {
		return `schema "part"

type Part {
    id String primary
    ` + prop + ` String
}
`
	}
	write := func(name, content string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600), name)
	}
	write("one.yammm", body("a"))
	write("two.yammm", body("b"))
	write("main.yammm", `schema "app"

import "./one.yammm" as x
import "./two.yammm" as y

type T {
    id String primary
    --> A (one) x.Part
    --> B (one) y.Part
}
`)

	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
	})
	require.Error(t, diagnostictest.Err(res), "two schemas declaring one name must not both register")

	var found bool
	for is := range res.Issues() {
		if is.Code().String() != "E_DUPLICATE_SCHEMA" {
			continue
		}
		found = true
		msg := is.Message()
		assert.NotContains(t, msg, "register schema:", "the diagnostic leaks the raw Go error")
		assert.Contains(t, msg, `"part"`, "the colliding schema")
		assert.Contains(t, msg, "one.yammm", "the source already holding the name")
		assert.False(t, is.Span().IsZero(), "the diagnostic carries no span; it should point at the schema declaration")
		related := is.Related()
		if assert.Len(t, related, 1) {
			assert.True(t, strings.HasSuffix(related[0].Span.Source.String(), "one.yammm"), "related = %v, want the declaration in one.yammm that already holds the name", related)
			assert.Equal(t, 1, related[0].Span.Start.Line)
			assert.Contains(t, related[0].Message, `"part"`)
		}
	}
	assert.True(t, found, "no E_DUPLICATE_SCHEMA was reported for a schema-name collision")
}

// The file at the import's relative path is in the working directory and nowhere else, so a loader that fell
// back to a working-directory read would find it and load clean.
func TestLoadString_ImportDoesNotReadTheWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	const imported = "shared.yammm"
	// A relative path reaches findImport, and a bare name is refused a tier earlier as module-style.
	const importSpec = "./" + imported
	require.NoError(t, os.WriteFile(filepath.Join(dir, imported), []byte(`schema "shared"

type Shared {
	id String primary
}
`), 0o600))
	t.Chdir(dir)

	// With an empty module root and no synthetic root, only the in-memory set can answer, and it holds the
	// entry file alone.
	sources := map[string][]byte{"main.yammm": []byte(mainImportHead + importSpec + `"

type Main {
	id String primary
}
`)}
	_, res := schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm")
	require.Error(t, res, "the import resolved with no module root in play: the working directory was read")
	assert.Contains(t, res.Error(), "not among the pre-registered sources, and no module root is in play")
}

// syntheticRootSources holds an entry that imports its dependency module-style, which both import guards
// reject without a synthetic root.
func syntheticRootSources() map[string][]byte {
	return map[string][]byte{
		"a/b/x.yammm": []byte(coreSchema),
		"main.yammm": []byte(`schema "app"

import "a/b/x" as core

type County {
	fips String primary
	--> IN_REGION (one) core.Region
}
`),
	}
}

func firstError(result diagnostic.Result) string {
	var b strings.Builder
	for _, issue := range slices.Collect(result.Issues()) {
		b.WriteString(issue.Message())
		b.WriteString("; ")
	}
	return b.String()
}

func typeIDByName(t *testing.T, s schema.Schema) map[string]schema.TypeID {
	t.Helper()
	out := map[string]schema.TypeID{}
	for cs := range s.Closure() {
		for ty := range cs.Types() {
			out[ty.Name()] = ty.ID()
		}
	}
	return out
}

// StructuralHash is path-independent, so it agrees across the two loads while every source differs.
func TestWithSyntheticRoot_SameSchemaDifferentIdentities(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	disk, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, syntheticRootSources(), "main.yammm", schema.WithModuleRoot("/project"), schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res), "module-root load: %s", firstError(res))
	embedded, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, syntheticRootSources(), "main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res), "synthetic-root load: %s", firstError(res))

	assert.Equal(t, schema.StructuralHash(disk), schema.StructuralHash(embedded), "StructuralHash differs across roots")

	diskIDs, embeddedIDs := typeIDByName(t, disk), typeIDByName(t, embedded)
	require.Len(t, embeddedIDs, len(diskIDs), "closure type counts")
	for name, embeddedID := range embeddedIDs {
		diskID, ok := diskIDs[name]
		require.True(t, ok, "type %q absent from the module-root load", name)
		assert.NotEqual(t, diskID.SourceID().String(), embeddedID.SourceID().String(), "type %q kept its schema path across roots", name)
		assert.True(t, strings.HasPrefix(embeddedID.SourceID().String(), "embedded://app/"), "type %q is not under the synthetic root: %s", name, embeddedID.SourceID())
	}
}

// A consumer's persisted snapshots are keyed to the derived string byte for byte, so a change of
// normalization would re-key every one.
func TestWithSyntheticRoot_DerivedIdentityIsExact(t *testing.T) {
	t.Parallel()

	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://root"), schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res), firstError(res))

	assert.Equal(t, "embedded://root/main.yammm", s.SourceID().String(), "entry identity")
	assert.Equal(t, "embedded://root/a/b/x.yammm", typeIDByName(t, s)["Region"].SourceID().String(), "imported identity")
}

func TestWithSyntheticRoot_ModuleStyleImportResolves(t *testing.T) {
	t.Parallel()

	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res), firstError(res))
	require.Len(t, slices.Collect(s.Imports()), 1)
	assert.False(t, slices.Collect(s.Imports())[0].Schema().IsZero(), "the import resolved to no schema")
}

// "./dep" from "main.yammm" is "dep.yammm", and so is "../dep" from "sub/main.yammm".
func TestWithSyntheticRoot_RelativeImportResolvesByKey(t *testing.T) {
	t.Parallel()

	dep := []byte(coreSchema)
	main := func(imp string) []byte {
		return []byte(countyImporting(imp))
	}
	for _, tc := range []struct {
		name, entry, imp, depKey, wantID string
	}{
		{"sibling", "main.yammm", "./dep", "dep.yammm", "embedded://app/dep.yammm"},
		{"parent", "sub/main.yammm", "../dep", "dep.yammm", "embedded://app/dep.yammm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sources := map[string][]byte{tc.depKey: dep, tc.entry: main(tc.imp)}
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, tc.entry,
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			require.NoError(t, diagnostictest.Err(res), firstError(res))
			assert.Equal(t, tc.wantID, slices.Collect(s.Imports())[0].ResolvedSourceID().String())
		})
	}
}

// Each of these keys cleans to ".", which is the root itself and not a source.
func TestWithSyntheticRoot_KeyResolvingToRootIsError(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"", ".", "./", "a/.."} {
		t.Run("key="+key, func(t *testing.T) {
			t.Parallel()
			sources := map[string][]byte{key: []byte(sSchema)}
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, key,
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			require.Error(t, diagnostictest.Err(res), "expected key %q to be rejected", key)
			assert.Contains(t, firstError(res), "resolves to the synthetic root itself")
		})
	}
}

// A key that looks absolute only once cleaned or in NFC is refused as its normalized spelling is.
func TestWithSyntheticRoot_AbsoluteKeyIsError(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"/abs/main.yammm", "C:/main.yammm", "./C:/main.yammm", "a/../C:/main.yammm", "\u212a:/main.yammm"} {
		sources := map[string][]byte{key: []byte(sSchema)}
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, key,
				schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
		})
		require.Error(t, diagnostictest.Err(res), "expected the key %q to be rejected", key)
		assert.Contains(t, firstError(res), "must be relative to the synthetic root", key)
	}
}

// A key names a file, and each of these names a directory above the root.
func TestWithSyntheticRoot_KeyNamingADirectoryAboveTheRootIsError(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"..", "../..", "a/../..", "../x/.."} {
		sources := map[string][]byte{key: []byte(sSchema)}
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, key,
				schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
		})
		assert.Contains(t, firstError(res), "names a directory above the synthetic root", key)
	}
}

// The pre-registered key and the import-resolved candidate are spelled differently and must land on one
// identity.
func TestWithSyntheticRoot_DotSlashKeyMatchesBareKey(t *testing.T) {
	t.Parallel()

	src := syntheticRootSources()
	dotted := map[string][]byte{
		"./a/b/x.yammm": src["a/b/x.yammm"],
		"./main.yammm":  src["main.yammm"],
	}
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), dotted, "./main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://root"), schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res), firstError(res))
	assert.Equal(t, "embedded://root/main.yammm", s.SourceID().String(), "entry identity")
	assert.Equal(t, "embedded://root/a/b/x.yammm", typeIDByName(t, s)["Region"].SourceID().String(), "imported identity")
}

// schema/gogen writes a key outside the root for an entry that sits outside the module root. The identity
// keeps the "..", because the joined string is never cleaned.
func TestWithSyntheticRoot_KeyEscapingRootResolves(t *testing.T) {
	t.Parallel()

	src := syntheticRootSources()
	sources := map[string][]byte{
		"a/b/x.yammm":   src["a/b/x.yammm"],
		"../main.yammm": src["main.yammm"],
	}
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "../main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://root"), schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res), firstError(res))
	assert.Equal(t, "embedded://root/../main.yammm", s.SourceID().String(), "entry identity")
	if assert.Len(t, slices.Collect(s.Imports()), 1, "the module-style import did not resolve from an escaping entry key") {
		assert.False(t, slices.Collect(s.Imports())[0].Schema().IsZero(), "the module-style import did not resolve from an escaping entry key")
	}
}

// A consumer that adds a slash or capitalizes the scheme must not re-key its snapshots.
func TestWithSyntheticRoot_NormalizedRootMintsOneIdentity(t *testing.T) {
	t.Parallel()

	for root, want := range map[string]string{
		"embedded://root":          "embedded://root/main.yammm",
		"embedded://root/":         "embedded://root/main.yammm",
		"embedded://root///":       "embedded://root/main.yammm",
		"embedded://root/.":        "embedded://root/main.yammm",
		"EMBEDDED://root":          "embedded://root/main.yammm",
		"embedded://root/sub":      "embedded://root/sub/main.yammm",
		"embedded://root/sub///":   "embedded://root/sub/main.yammm",
		"embedded://root//sub":     "embedded://root/sub/main.yammm",
		"embedded://root/./sub":    "embedded://root/sub/main.yammm",
		"embedded://root/sub/x/..": "embedded://root/sub/main.yammm",
		"Embedded://root/sub":      "embedded://root/sub/main.yammm",
		"embedded://cafe\u0301":    "embedded://caf\u00e9/main.yammm",
		"embedded://caf\u00e9":     "embedded://caf\u00e9/main.yammm",
	} {
		t.Run("root="+root, func(t *testing.T) {
			t.Parallel()
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot(root), schema.WithWarnings(warn))
			})
			require.NoError(t, diagnostictest.Err(res), firstError(res))
			assert.Equal(t, want, s.SourceID().String())
		})
	}
}

// Without an authority, "embedded://" and "embedded:" would both join main.yammm as "embedded:/main.yammm". A
// root with no scheme, such as ".", reads as a directory.
func TestWithSyntheticRoot_RootNamesAnAuthority(t *testing.T) {
	t.Parallel()

	for _, root := range []string{
		"embedded://", "embedded:///", "embedded:///app", "embedded:", "embedded:app",
		".", "app", "C:app", "://app", "1x://app", "em bedded://app", "C://app",
		`embedded://app\sub`, `embedded://a\pp`, "embedded://app/..", "embedded://app/../x", "embedded://app/sub/../../x",
	} {
		t.Run("root="+root, func(t *testing.T) {
			t.Parallel()
			_, msg := loadUnderRoot(t, root)
			assert.True(t, strings.HasPrefix(msg, refusedRoot(root)), "root %q: %q, want it refused by its form", root, msg)
		})
	}
	for _, root := range []string{"embedded://app", "x-y.z+1://app", "x0://app", "test://unit/fixtures"} {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
				schema.WithSourcesOnly(true), schema.WithSyntheticRoot(root), schema.WithWarnings(warn))
		})
		assert.NoError(t, diagnostictest.Err(res), "%q %s", root, firstError(res))
	}
}

// Windows would read a\b.yammm as a/b.yammm and every other host as one file name.
func TestWithSyntheticRoot_BackslashKeyIsRefusedOnEveryHost(t *testing.T) {
	t.Parallel()

	src := syntheticRootSources()
	for _, tc := range []struct{ name, entry, dep string }{
		{"the entry", `sub\main.yammm`, "a/b/x.yammm"},
		{"an imported source's key", "main.yammm", `a\b/x.yammm`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sources := map[string][]byte{tc.entry: src["main.yammm"], tc.dep: src["a/b/x.yammm"]}
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, tc.entry,
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			require.Error(t, diagnostictest.Err(res), "expected a key holding a backslash to be rejected")
			msg := firstError(res)
			assert.Contains(t, msg, "holds a backslash")
			assert.Contains(t, msg, "under synthetic root embedded://app")
		})
	}
}

// An absolute-looking root would collide with file-backed identities.
func TestWithSyntheticRoot_InvalidRoot(t *testing.T) {
	t.Parallel()

	for _, root := range []string{"", "/", "/embedded", "C:/embedded"} {
		t.Run("root="+root, func(t *testing.T) {
			t.Parallel()
			_, msg := loadUnderRoot(t, root)
			assert.True(t, strings.HasPrefix(msg, refusedRoot(root)), "root %q: %q, want it refused by its form", root, msg)
		})
	}
}

func TestWithSyntheticRoot_IsHermeticByItself(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "a", "b"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a", "b", "x.yammm"), syntheticRootSources()["a/b/x.yammm"], 0o600))
	t.Chdir(dir)
	for name, opts := range map[string][]schema.Option{
		"the root alone":            {schema.WithSyntheticRoot("embedded://app")},
		"the root and sources-only": {schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app")},
	} {
		t.Run(name, func(t *testing.T) {
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm", append([]schema.Option{schema.WithWarnings(warn)}, opts...)...)
			})
			require.False(t, s.IsZero(), "the load failed: %s", firstError(res))
			require.NoError(t, diagnostictest.Err(res), firstError(res))
			entryOnly := map[string][]byte{"main.yammm": syntheticRootSources()["main.yammm"]}
			_, res = diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), entryOnly, "main.yammm", append([]schema.Option{schema.WithWarnings(warn)}, opts...)...)
			})
			const want = `cannot read import "a/b/x": not among the pre-registered sources; synthetic root embedded://app; `
			assert.True(t, res.HasCode(schema.E_IMPORT_RESOLVE), "an import the sources do not hold drew %q; want E_IMPORT_RESOLVE %q", firstError(res), want)
			assert.Equal(t, want, firstError(res))
		})
	}
}

// "The option was not given" and "the option was given a bad value" must stay apart.
func TestWithSyntheticRoot_EmptyRootIsNotSilentlyIgnored(t *testing.T) {
	t.Parallel()

	_, err := schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
		schema.WithSourcesOnly(true), schema.WithSyntheticRoot(""))
	require.Error(t, err, "expected an empty synthetic root to be rejected")
}

// A load registers the imported source under exactly the key the function returns, and where the function
// refuses, the load refuses too.
func TestSyntheticImportKey_IsTheLoadersLookup(t *testing.T) {
	t.Parallel()

	const root = "embedded://app"
	dep := []byte(coreSchema)
	for _, tc := range []struct {
		name, importer, imp, want string
	}{
		{"module-style", "main.yammm", "dep", "dep.yammm"},
		{"module-style with the extension", "main.yammm", "lib/dep.yammm", "lib/dep.yammm"},
		{"module-style from a nested importer", "a/b/main.yammm", "lib/dep", "lib/dep.yammm"},
		{"a sibling", "a/b/main.yammm", "./dep", "a/b/dep.yammm"},
		{"a parent", "a/b/main.yammm", "../dep", "a/dep.yammm"},
		{"above the root", "a/main.yammm", "../../dep", ""},
		{"from an importer above the root", "../x/main.yammm", "./dep", ""},
		{"cleaned", "main.yammm", "lib/./x/../dep", "lib/dep.yammm"},
		{"a decomposed name", "main.yammm", "café/dep", "café/dep.yammm"},
		{"a backslash", "main.yammm", `lib\dep`, ""},
		{"a path whose last segment is a dot dot", "a/main.yammm", "./x.yammm/..", ""},
		{"an importer key that names a directory", "sub/main.yammm/", "./dep", ""},
		{"an importer key with a dot segment", "sub/./main.yammm", "../dep", "dep.yammm"},
		{"an importer key holding a backslash", `sub\main.yammm`, "./dep", ""},
		{"an absolute importer key", "/abs/main.yammm", "./dep", ""},
		{"an importer key that cleans to a drive", "./C:/main.yammm", "./dep", ""},
		{"an import NFC turns into a drive", "main.yammm", "\u212a:/x", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := module.SyntheticImportKey(tc.importer, tc.imp)
			if tc.want == "" {
				require.Error(t, err, "SyntheticImportKey = %q, want an error", got)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.want, got, "SyntheticImportKey")
			}

			main := []byte(countyImporting(strings.ReplaceAll(tc.imp, `\`, `\\`)))
			sources := map[string][]byte{tc.importer: main}
			if tc.want != "" {
				sources[tc.want] = dep
			} else {
				sources[tc.imp+".yammm"] = dep
			}
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, tc.importer,
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot(root), schema.WithWarnings(warn))
			})
			if tc.want == "" {
				require.Error(t, diagnostictest.Err(res), "the loader accepted an import SyntheticImportKey refuses")
				return
			}
			require.NoError(t, diagnostictest.Err(res), firstError(res))
			assert.Equal(t, root+"/"+tc.want, slices.Collect(s.Imports())[0].ResolvedSourceID().String(), tc.imp)
		})
	}
}

// The key is judged once cleaned and in NFC, whatever the sources hold at it.
func TestWithSyntheticRoot_AnImportAboveTheRootEscapes(t *testing.T) {
	t.Parallel()
	dep := []byte(coreSchema)
	for _, tc := range []struct{ name, entry, imp, depKey string }{
		{"from the root", "main.yammm", "../dep", "../dep.yammm"},
		{"through a subdirectory", "a/main.yammm", "../../dep", "../dep.yammm"},
		{"module-style, climbing by text", "main.yammm", "a/../../dep", "../dep.yammm"},
		{"from an importer above the root", "../x/main.yammm", "./dep", "../x/dep.yammm"},
		{"absolute", "main.yammm", "/dep", "dep.yammm"},
		{"absolute, holding a format character", "main.yammm", "/de\u200bp", "dep.yammm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			main := []byte(countyImporting(tc.imp))
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{tc.depKey: dep, tc.entry: main}, tc.entry,
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "an import above the synthetic root loaded")
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_PATH_ESCAPE: 1})
			for issue := range res.Issues() {
				assert.Equal(t, 3, issue.Span().Start.Line, "the escape is at the declaration")
				assert.Contains(t, issue.Message(), "escapes the synthetic root")
			}
		})
	}
}

// A colon is refused in an import path on every host, so the path is E_IMPORT_RESOLVE on its text before any
// root judges where it leads.
func TestWithSyntheticRoot_ADriveSpellingIsRefusedOnItsText(t *testing.T) {
	t.Parallel()
	dep := []byte(coreSchema)
	for _, imp := range []string{"C:/dep", "./C:/dep", "\u212a:/dep"} {
		t.Run(imp, func(t *testing.T) {
			t.Parallel()
			main := []byte(countyImporting(imp))
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"dep.yammm": dep, "main.yammm": main}, "main.yammm",
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "an import spelling a drive loaded")
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
			for issue := range res.Issues() {
				assert.Equal(t, 3, issue.Span().Start.Line, "the character rule is at the declaration")
				assert.Contains(t, issue.Message(), "which Windows refuses in a file name")
			}
		})
	}
}

// "..x" is a name, not a climb.
func TestWithSyntheticRoot_ANameThatBeginsWithTwoDotsStaysUnderTheRoot(t *testing.T) {
	t.Parallel()
	dep := []byte(coreSchema)
	for _, imp := range []string{"..x/dep", "./..x/dep"} {
		t.Run(imp, func(t *testing.T) {
			t.Parallel()
			main := []byte(countyImporting(imp))
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"..x/dep.yammm": dep, "main.yammm": main}, "main.yammm",
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			require.False(t, s.IsZero(), "import %q drew %v; want it loaded", imp, issueCodes(res))
			require.Zero(t, res.Len(), "%q %v", imp, issueCodes(res))
		})
	}
}

// syntheticRootRows holds each root with the form the rule gives it. An empty form is a refusal, and why
// names the reason.
var syntheticRootRows = []struct {
	root, form, why string
}{
	{"embedded://rdata", "embedded://rdata", "scheme, reg-name"},
	{"embedded://your-app", "embedded://your-app", `"-" is unreserved`},
	{"embedded://app", "embedded://app", "scheme, reg-name"},
	{"embedded://root", "embedded://root", "scheme, reg-name"},
	{"embedded://gen", "embedded://gen", "scheme, reg-name"},
	{"test://refs", "test://refs", "scheme, reg-name"},
	{"test://lib", "test://lib", "scheme, reg-name"},
	{"test://unit/fixtures", "test://unit/fixtures", "path-abempty"},
	{"x-y.z+1://app", "x-y.z+1://app", `scheme = ALPHA *( ALPHA / DIGIT / "+" / "-" / "." )`},
	{"embedded://root/sub", "embedded://root/sub", "path-abempty"},

	{"EMBEDDED://App", "embedded://App", "a scheme is case-insensitive; the authority keeps its case"},
	{"embedded://app/", "embedded://app", "an empty path"},
	{"embedded://app///", "embedded://app", "empty segments"},
	{"embedded://app//sub", "embedded://app/sub", "an empty segment"},
	{"embedded://app/./sub/x/..", "embedded://app/sub", "dot segments are removed"},
	{"embedded://cafe\u0301/re\u0301sume\u0301", "embedded://caf\u00e9/r\u00e9sum\u00e9", "ucschar, in NFC"},
	{"embedded://\u65e5\u672c/\u8a9e", "embedded://\u65e5\u672c/\u8a9e", "ucschar"},

	// RFC 3986's reg-name and segment characters: each mark, the letters and digits at both ends of their
	// ranges, and the shortest scheme.
	{"embedded://A-Za-z0-9._~", "embedded://A-Za-z0-9._~", "unreserved"},
	{"embedded://a!$&'()*+,;=b", "embedded://a!$&'()*+,;=b", "sub-delims"},
	{"embedded://app/a!$&'()*+,;=b", "embedded://app/a!$&'()*+,;=b", "sub-delims in a segment"},
	{"embedded://app/a:b@c", "embedded://app/a:b@c", `pchar admits ":" and "@"`},
	{"embedded://app/C:/x", "embedded://app/C:/x", `pchar admits ":"; the identity is no host path`},
	{"embedded://app/...", "embedded://app/...", "a segment of dots that is no dot segment"},
	{"embedded://...", "embedded://...", "a reg-name of dots that is no dot segment"},
	{"ab://x", "ab://x", "the shortest scheme a root takes"},

	{"", "", "no scheme"},
	{"embedded:", "", `no "//"`},
	{"embedded:app", "", `no "//"`},
	{"embedded://", "", "a root names an authority: narrowed from reg-name, which may be empty"},
	{"embedded:///", "", "an empty authority"},
	{"embedded:///app", "", "an empty authority"},
	{".", "", "no scheme"},
	{"app", "", "no scheme"},
	{"://app", "", "an empty scheme"},
	{"1x://app", "", "a scheme starts with a letter"},
	{"em bedded://app", "", "a space in the scheme"},
	{"em_bedded://app", "", `"_" is no scheme character`},
	{"em~b://app", "", `"~" is no scheme character`},
	{"\u212ax://app", "", "a scheme is ASCII"},
	{"C://app", "", "narrowed: a one-letter scheme reads as a drive on a host that has them"},
	{"c://app", "", "narrowed: a one-letter scheme"},
	{"string://a", "", "narrowed: string:// is the identity LoadString mints"},
	{"STRING://a", "", "narrowed: string://, in any case"},
	{"embedded://.", "", "narrowed: an authority that is a dot segment"},
	{"embedded://..", "", "narrowed: an authority that is a dot segment"},
	{"embedded://./sub", "", "narrowed: an authority that is a dot segment"},
	{"embedded://app:8080", "", `narrowed: no port; ":" is no reg-name character`},
	{"embedded://a:b", "", `":" is no reg-name character, and "b" is no port`},
	{"embedded://user@app", "", `narrowed: no userinfo; "@" is no reg-name character`},
	{"embedded://[::1]", "", "narrowed: no IP literal"},

	// Some of these characters are narrowed from what RFC 3986 or 3987 admits.
	{"embedded://app?q", "", "a query"},
	{"embedded://app#f", "", "a fragment"},
	{"embedded://a?b#c", "", "a query and a fragment"},
	{"embedded://app/p?a/../b", "", "a query"},
	{"embedded://app/p#a/../b", "", "a fragment"},
	{"embedded://app?x/../../y", "", "a query"},
	{"embedded://a b", "", "a space"},
	{"embedded://app/a b", "", "a space"},
	{"embedded://app ", "", "a space"},
	{" embedded://app", "", "a space"},
	{"embedded://app\x00", "", "a control character"},
	{"embedded://app/sub\x00", "", "a control character"},
	{"embedded://a\tb", "", "a control character"},
	{"embedded://app\n", "", "a control character"},
	{"embedded://app\x7f", "", "a control character"},
	{"embedded://a\u0085b", "", "a C1 control character"},
	{"embedded://a\u00a0b", "", "narrowed from ucschar: a space"},
	{"embedded://a\u2028b", "", "narrowed from ucschar: a line separator is a space"},
	{"embedded://a\u3000b", "", "narrowed from ucschar: a space"},
	{`embedded://app\sub`, "", "a backslash"},
	{`embedded://a\pp`, "", "a backslash"},
	{`embedded://app/sub\x`, "", "a backslash"},
	{`embedded://a"b`, "", `'"'`},
	{"embedded://a<b>", "", `"<" and ">"`},
	{"embedded://a^b", "", `"^"`},
	{"embedded://a`b", "", "a grave accent"},
	{"embedded://a\u1fefb", "", "U+1FEF, which NFC makes a grave accent"},
	{"embedded://a{b}", "", `"{" and "}"`},
	{"embedded://a|b", "", `"|"`},
	{"embedded://app/a[b]", "", `"[" and "]"`},
	{"embedded://a%41b", "", "narrowed: no percent escape, which would give one root two spellings"},
	{"embedded://app/a%2Fb", "", "narrowed: no percent escape"},
	{"embedded://app/%", "", `"%" alone is no escape`},
	{"embedded://a\xffb", "", "not valid UTF-8"},
	{"embedded://app/\xc3", "", "not valid UTF-8"},

	{"embedded://app/..", "", "a path above the authority"},
	{"embedded://app/../x", "", "a path above the authority"},
	{"embedded://app/sub/../../x", "", "a path above the authority"},
}

func loadUnderRoot(t *testing.T, root string) (schema.Schema, string) {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
		schema.WithSourcesOnly(true), schema.WithSyntheticRoot(root))
	if err != nil {
		return schema.Schema{}, err.Error()
	}
	return s, ""
}

func refusedRoot(root string) string {
	return "schema.LoadSourcesWithEntry: WithSyntheticRoot(" + diagnostic.QuoteValue(root) +
		"): want a root of the form scheme://authority, such as embedded://app: "
}

// The load refuses the root before it reads the sources it is given.
func TestWithSyntheticRoot_ARefusedRootDrawsNoIssue(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		root    string
		sources map[string][]byte
	}{
		{"app", nil},
		{"app", syntheticRootSources()},
		{strings.Repeat("app", 2000), syntheticRootSources()},
	} {
		s, err := schema.LoadSourcesWithEntry(t.Context(), row.sources, "main.yammm", schema.WithSyntheticRoot(row.root))
		want := refusedRoot(row.root) + "the root names no scheme"
		assert.True(t, s.IsZero(), "err = %v; want %q", err, want)
		require.EqualError(t, err, want)
		_, ok := errors.AsType[*diagnostic.ResultError](err)
		assert.False(t, ok, "err = %#v; want an error with no diagnostics", err)
	}
}

// A root with a form loads under that form, and the form loads as itself.
func TestWithSyntheticRoot_IsJudgedWhole(t *testing.T) {
	t.Parallel()
	for _, row := range syntheticRootRows {
		t.Run("root="+row.root, func(t *testing.T) {
			t.Parallel()
			s, msg := loadUnderRoot(t, row.root)
			if row.form == "" {
				require.True(t, s.IsZero(), "the root loaded; want a refusal (%s)", row.why)
				want := refusedRoot(row.root)
				assert.True(t, strings.HasPrefix(msg, want), "refused with %q; want %q first", msg, want)
				return
			}
			require.False(t, s.IsZero(), "refused: %s; want the form %q (%s)", msg, row.form, row.why)
			assert.Equal(t, row.form, s.ModuleRoot(), row.why)
			assert.Equal(t, row.form+"/main.yammm", s.SourceID().String(), "the entry identity")
			again, msg := loadUnderRoot(t, row.form)
			if assert.False(t, again.IsZero(), "the form %q does not load as itself: %s", row.form, msg) {
				assert.Equal(t, row.form, again.ModuleRoot(), "the form loads as itself")
			}
		})
	}
}

// rootCharacterAdmitted states RFC 3986's character sets: unreserved and sub-delims in the authority, pchar
// in a path segment. Past ASCII it admits a letter, mark, number, punctuation or symbol.
func rootCharacterAdmitted(r rune, inPath bool) bool {
	const unreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~"
	const subDelims = "!$&'()*+,;="
	switch {
	case r >= utf8.RuneSelf:
		return unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S)
	case strings.ContainsRune(unreserved+subDelims, r):
		return true
	}
	return inPath && (r == ':' || r == '@')
}

// The characters are every ASCII one but "/", and a sample past ASCII.
func TestWithSyntheticRoot_AdmitsRFC3986sCharactersAlone(t *testing.T) {
	t.Parallel()
	runes := []rune{0x80, 0x85, 0x9f, 0xa0, 0xa1, 0xad, 0xe9, 0x2003, 0x2028, 0x2029, 0x200d, 0x200e, 0x202e, 0x2066, 0x3000, 0x65e5, 0xe000, 0xfeff, 0xfffd, 0xfffe, 0x1f600, 0xe0001, 0x10ffff}
	for r := range rune(utf8.RuneSelf) {
		runes = append(runes, r)
	}
	for _, r := range runes {
		if r == '/' {
			continue
		}
		for _, inPath := range []bool{false, true} {
			root := "embedded://a" + string(r) + "b"
			if inPath {
				root = "embedded://app/a" + string(r) + "b"
			}
			s, msg := loadUnderRoot(t, root)
			assert.Equal(t, rootCharacterAdmitted(r, inPath), !s.IsZero(), "root %q (U+%04X, in the path: %t) loaded: %s", root, r, inPath, msg)
		}
	}
}

func TestWithSyntheticRoot_OneIdentityMeansOneForm(t *testing.T) {
	t.Parallel()
	formOf := map[string]string{}
	for _, row := range syntheticRootRows {
		s, _ := loadUnderRoot(t, row.root)
		if s.IsZero() {
			continue
		}
		id := s.SourceID().String()
		if form, seen := formOf[id]; seen {
			assert.Equal(t, form, s.ModuleRoot(), "two forms mint %q", id)
		}
		formOf[id] = s.ModuleRoot()
		assert.True(t, strings.HasSuffix(id, "/main.yammm"), "root %q: the identity %q is not its form %q joined to the key", row.root, id, s.ModuleRoot())
		assert.Equal(t, s.ModuleRoot(), strings.TrimSuffix(id, "/main.yammm"), "root %q: the identity is its form joined to the key", row.root)
	}
	require.GreaterOrEqual(t, len(formOf), 15, "roots loaded")
}

// A refusal never advises a form that the rule refuses.
func TestWithSyntheticRoot_RefusalNamesItsReason(t *testing.T) {
	t.Parallel()
	for root, want := range map[string]string{
		"app":                 "of the form scheme://authority, such as embedded://app: the root names no scheme",
		"embedded://":         "names no authority",
		"C://app":             "one letter, which reads as a drive",
		"string://a":          "names a LoadString source",
		"embedded://.":        `the dot segment "."`,
		"embedded://..":       `the dot segment ".."`,
		"embedded://app:8080": `authority holds ':'; a root names no user and no port`,
		"embedded://user@app": `authority holds '@'`,
		"embedded://app?q":    `the root holds '?'`,
		"embedded://a?b#c":    `the root holds '?'`,
		"embedded://a b/c#d":  `the root holds ' '`,
		"embedded://app/p#f":  `the root holds '#'`,
		"embedded://a b":      `the root holds ' '`,
		"embedded://app\x00":  `the root holds '\x00'`,
		`embedded://app\sub`:  `the root holds '\\'`,
		"embedded://app/%41":  `the root holds '%'`,
		"embedded://a\u1fefb": "the root holds '`'",
		"embedded://a\xffb":   "not valid UTF-8",
		"embedded://app/../x": "climbs above its authority",
	} {
		_, msg := loadUnderRoot(t, root)
		assert.Contains(t, msg, want, root)
		assert.NotContains(t, msg, "use a scheme prefix", "root %q is advised to use a scheme prefix", root)
	}
}

// The authority's ":" and "@" get messages of their own.
func TestWithSyntheticRoot_TheCharacterRefusalStatesTheRule(t *testing.T) {
	t.Parallel()
	const rule = "after its scheme a root holds letters, digits, / and the marks - . _ ~ ! $ & ' ( ) * + , ; =, with : and @ in its path alone, and printable characters past ASCII, so no space, control or format character, backslash, percent escape, query or fragment"
	_, msg := loadUnderRoot(t, "embedded://a b")
	assert.Contains(t, msg, "the root holds ' '; "+rule)
}

func TestLoad_ASchemaNameThatIsNoIdentifierIsRefused(t *testing.T) {
	t.Parallel()

	s, err := schema.LoadString(t.Context(), "schema \"my schema\"\n\ntype T {\n    id String primary\n}\n", "s.yammm")
	assert.True(t, s.IsZero(), "a schema whose name is no identifier must not load")
	require.ErrorIs(t, err, schema.E_INVALID_NAME)
	require.NotErrorIs(t, err, diagnostic.E_INTERNAL, "an authoring error must not be reported as the loader's")
	require.NotErrorIs(t, err, schema.E_DUPLICATE_TYPE, "an authoring error must not be reported as the loader's")
}

// The error has no position for the entry, and stands at the declaration for an import.
func TestLoad_RefusesAnOversizedSource(t *testing.T) {
	t.Parallel()

	sized := func(n int) []byte {
		b := make([]byte, n)
		copy(b, "schema \"big\"\n")
		for i := len("schema \"big\"\n"); i < n; i++ {
			b[i] = ' '
		}
		return b
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "exact.yammm"), sized(16<<20), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "big.yammm"), sized(16<<20+1), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.yammm"), []byte("schema \"main\"\n\nimport \"./big.yammm\" as b\n\ntype T {\n    id String primary\n}\n"), 0o600))

	_, err := schema.Load(t.Context(), filepath.Join(dir, "exact.yammm"), schema.WithModuleRoot(dir))
	require.NoError(t, err, "a source of exactly 16 MiB must load")
	for name, want := range map[string]int{"big.yammm": 0, "main.yammm": 3} {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.Load(t.Context(), filepath.Join(dir, name), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		})
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_LOAD_SOURCE_TOO_LARGE: 1})
		for issue := range res.Issues() {
			assert.Equal(t, diagnostic.Error, issue.Severity(), name)
			assert.Equal(t, want, issue.Span().Start.Line, name)
		}
	}
}

// An empty source key names no file, and a file-backed identity for it would be the working directory's.
func TestLoadSourcesWithEntry_EmptyKeyIsRefused(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"":        []byte(alphaSchema),
		"b.yammm": []byte(bravoSchema),
	}
	rows := []struct {
		name string
		root func(t *testing.T) string
	}{
		{"no module root", func(*testing.T) string { return "" }},
		// Joined under a root, the empty key would name the root directory.
		{"a module root", func(t *testing.T) string {
			t.Helper()
			return t.TempDir()
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root := row.root(t)
			for i := range 20 {
				_, err := schema.LoadSourcesWithEntry(t.Context(), sources, "", schema.WithSourcesOnly(true), schema.WithModuleRoot(root))
				require.ErrorIs(t, err, schema.E_LOAD_IO_FAILURE, "run %d", i)
				require.ErrorIs(t, err, location.ErrEmptyPath, "run %d", i)
			}
		})
	}
}

// Registering both would let one key's content stand for the other.
func TestLoadSourcesWithEntry_TwoKeysNamingOneSourceAreRefused(t *testing.T) {
	t.Parallel()

	src := []byte(alphaSchema)
	rows := []struct {
		name string
		keys func(t *testing.T, root string) (string, string)
	}{
		{
			name: "a key with a dot segment",
			keys: func(*testing.T, string) (string, string) { return "./a.yammm", "a.yammm" },
		},
		{
			name: "an absolute key and a relative key",
			keys: func(_ *testing.T, root string) (string, string) { return filepath.Join(root, "a.yammm"), "a.yammm" },
		},
		{
			name: "a key typed in another case",
			keys: func(t *testing.T, root string) (string, string) {
				t.Helper()
				if !yammmtest.CaseFoldingFilesystem(t, root) {
					t.Skip("the filesystem is case-sensitive, so two spellings name two files")
				}
				require.NoError(t, os.WriteFile(filepath.Join(root, "A.yammm"), src, 0o600))
				return "A.yammm", "a.yammm"
			},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			first, second := row.keys(t, root)
			sources := map[string][]byte{first: src, second: src}
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, second, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			assert.True(t, s.IsZero(), "want the two keys refused")
			require.True(t, res.HasFatal(), "want a Fatal E_LOAD_IO_FAILURE; got %v", res)
			require.True(t, res.HasCode(schema.E_LOAD_IO_FAILURE), "want a Fatal E_LOAD_IO_FAILURE; got %v", res)
			msg := diagnostictest.Err(res).Error()
			for _, key := range []string{first, second} {
				assert.Contains(t, msg, strconv.Quote(key), "the refusal names each key")
			}
		})
	}
}

// A load records each host path that names a source once, and a load under a synthetic root records none.
func TestLoadSourcesWithEntry_RecordsEachHostPathThatNamesASourceOnce(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	files := map[string]string{
		"dep.yammm":  depSchema,
		"mid.yammm":  "schema \"mid\"\n\nimport \"./dep\" as d\n",
		"main.yammm": "schema \"main\"\n\nimport \"./dep\" as d\nimport \"./mid\" as m\n",
	}
	for name, text := range files {
		writeHostPathFile(t, filepath.Join(root, name), text)
	}
	var loaded schema.Sources
	_, err = schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"main.yammm": []byte(files["main.yammm"])}, "main.yammm",
		schema.WithModuleRoot(root), schema.WithSourcesTo(&loaded))
	require.NoError(t, err)
	depID, err := location.SourceIDFromPath(filepath.Join(root, "dep.yammm"))
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(root, "dep.yammm")}, maps.Collect(loaded.Reads())[depID].ImportHostPaths)

	sources := map[string][]byte{}
	for name, text := range files {
		sources[name] = []byte(text)
	}
	_, err = schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm",
		schema.WithSyntheticRoot("embedded://app"), schema.WithSourcesTo(&loaded))
	require.NoError(t, err)
	reads := maps.Collect(loaded.Reads())
	require.Len(t, reads, len(files))
	for id, read := range reads {
		assert.Zero(t, read, "a synthetic source %s has no host path", id)
	}
}

// An explicit root is named as given, not as defaulted.
func TestLoadSourcesWithEntry_NamesAnExplicitRootAsGiven(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"main.yammm": []byte("schema \"main\"\n\nimport \"./missing\" as m\n")}, "main.yammm",
			schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	assert.Equal(t, []string{
		"E_IMPORT_RESOLVE@3:1 cannot read import \"./missing\": import file \"missing.yammm\" not found; module root " + rootIdentity(t, root) + ", given explicitly",
	}, issueLines(res))
}

// A source name that is not valid UTF-8 cannot be written as an identity.
func TestLoadString_RefusesASourceNameThatIsNotValidUTF8(t *testing.T) {
	t.Parallel()

	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), "schema \"s\"\n\ntype T {\n    id String primary\n}\n", "caf\xff", schema.WithWarnings(warn))
	})
	assert.True(t, s.IsZero(), "want the source name refused")
	require.True(t, res.HasFatal(), "want a Fatal E_LOAD_IO_FAILURE naming %v; got %v", location.ErrInvalidUTF8Path, res)
	require.True(t, res.HasCode(schema.E_LOAD_IO_FAILURE), "want a Fatal E_LOAD_IO_FAILURE naming %v; got %v", location.ErrInvalidUTF8Path, res)
	require.Contains(t, diagnostictest.Err(res).Error(), location.ErrInvalidUTF8Path.Error(), "%v", res)
	assert.Equal(t, []string{`E_LOAD_IO_FAILURE@0:0 source name "caf\xff": location: path is not valid UTF-8`}, issueLines(res), "the refusal names the source once")
}

func TestLoadSourcesWithEntry_EntryKeyChoosesTheSchema(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"a.yammm": []byte(alphaSchema),
		"b.yammm": []byte(bravoSchema),
	}
	for _, row := range []struct{ entry, want string }{
		{"a.yammm", "alpha"},
		{"b.yammm", "bravo"},
	} {
		s, err := schema.LoadSourcesWithEntry(t.Context(), sources, row.entry, schema.WithSourcesOnly(true), schema.WithModuleRoot(t.TempDir()))
		require.NoError(t, err, row.entry)
		require.False(t, s.IsZero(), "entry %s; want %q", row.entry, row.want)
		assert.Equal(t, row.want, s.Name(), "the schema entry %s chose", row.entry)
	}
}

// The order the map yields its keys in must not matter.
func TestLoadSourcesWithEntry_EmptyEntrySelectsTheSmallestKey(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{}
	for _, name := range []string{"hotel", "delta", "golf", "alpha", "foxtrot", "charlie", "echo", "bravo"} {
		sources[name+".yammm"] = []byte("schema \"" + name + "\"\n\ntype T {\n    id String primary\n}\n")
	}
	for i := range 20 {
		s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "", schema.WithSourcesOnly(true), schema.WithModuleRoot(t.TempDir()))
		require.NoError(t, err, "%d", i)
		require.False(t, s.IsZero(), "run %d; want the schema under alpha.yammm", i)
		require.Equal(t, "alpha", s.Name(), "run %d", i)
	}
}

func TestLoad_SourceBoundIsInclusive(t *testing.T) {
	t.Parallel()
	// The 16 MiB source is read on one goroutine, and the detector multiplies each byte.
	raceskip.Skip(t)

	head := "schema \"edge\"\n\ntype T {\n    id String primary\n}\n"
	exact := make([]byte, 16<<20)
	copy(exact, head)
	for i := len(head); i < len(exact); i++ {
		exact[i] = ' '
	}
	dir := writeSchemaDir(t, map[string]string{"edge.yammm": string(exact)})
	_, err := schema.Load(t.Context(), filepath.Join(dir, "edge.yammm"), schema.WithModuleRoot(dir))
	assert.NoError(t, err, "a source of exactly the bound must load")
}

func TestLoadSourcesWithEntry_ARefusedKeyNamesItsPathOnce(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "f"), []byte("x"), 0o600))
	for key, c := range map[string]struct{ spelling, base string }{
		"f/a.yammm":   {filepath.Join(root, "f", "a.yammm"), "a.yammm"},
		"b\xff.yammm": {strconv.Quote(filepath.Join(root, "b\xff.yammm")), `b\xff.yammm`},
	} {
		_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
			key:       []byte("schema \"a\"\n"),
			"m.yammm": []byte("schema \"m\"\n"),
		}, "m.yammm", schema.WithModuleRoot(root))
		re, ok := errors.AsType[*diagnostic.ResultError](err)
		require.True(t, ok, "key %q: %v, want a *diagnostic.ResultError", key, err)
		for issue := range re.Result.Issues() {
			assert.Equal(t, 1, strings.Count(issue.Message(), c.base), "key %q: %q names the key once", key, issue.Message())
			assert.Contains(t, issue.Message(), c.spelling, key)
		}
	}
}

func TestLoad_ARefusedModuleRootIsNamedOnce(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	entry := filepath.Join(dir, "main.yammm")
	require.NoError(t, os.WriteFile(entry, []byte("schema \"m\"\n"), 0o600))
	file := filepath.Join(dir, "afile")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	for name, root := range map[string]string{
		"not valid UTF-8":      filepath.Join(dir, "r\xff"),
		"a regular file":       file,
		"under a regular file": filepath.Join(file, "sub"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := schema.Load(t.Context(), entry, schema.WithModuleRoot(root))
			require.Error(t, err, "the load took the root")
			msg := err.Error()
			assert.Equal(t, 1, strings.Count(msg, strconv.Quote(root)), "message %q names the root once", msg)
			base := strconv.Quote(filepath.Base(root))
			assert.Equal(t, 1, strings.Count(msg, base[1:len(base)-1]), "message %q spells the root a second way", msg)
		})
	}
}

const absoluteStart = "it starts as a file-backed source's path does: with a slash, two backslashes, or a drive letter, a colon and a separator"

// A scheme would only make the key another relative key.
func TestLoadSources_AnAbsoluteKeyIsRefusedWithoutSchemeAdvice(t *testing.T) {
	t.Parallel()
	source := []byte(sASchema)
	for _, key := range []string{"/abs.yammm", "C:/abs.yammm"} {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{key: source}, key,
				schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
		})
		require.Error(t, diagnostictest.Err(res), "key %q loaded", key)
		msg := firstError(res)
		assert.Contains(t, msg, absoluteStart, key)
		assert.NotContains(t, msg, "scheme prefix", key)
	}
}

// A key names a file, so one that names a directory is refused whatever the disk holds at its element.
func TestLoadSources_AKeyThatNamesADirectoryIsRefused(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	source := []byte(sASchema)
	require.NoError(t, os.WriteFile(filepath.Join(root, "x.yammm"), source, 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(root, "d.yammm"), 0o750))
	sep := string(filepath.Separator)
	load := func(key string, opts ...schema.Option) error {
		_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{key: source}, key,
			append(opts, schema.WithSourcesOnly(true))...)
		return err
	}
	onDisk := schema.WithModuleRoot(root)
	synthetic := schema.WithSyntheticRoot("embedded://app")
	require.NoError(t, load("x.yammm", onDisk), "the plain key under the module root")
	require.NoError(t, load("x.yammm", synthetic), "the plain key under the synthetic root")
	type row struct {
		key  string
		opts []schema.Option
	}
	rows := []row{
		{"x.yammm" + sep, []schema.Option{onDisk}},
		{"x.yammm" + sep + ".", []schema.Option{onDisk}},
		{"d.yammm" + sep, []schema.Option{onDisk}},
		{"absent.yammm" + sep, []schema.Option{onDisk}},
		{filepath.Join(root, "x.yammm") + sep, []schema.Option{onDisk}},
		{filepath.Join(root, "x.yammm") + sep, nil},
		{sep, nil},
		{sep, []schema.Option{onDisk}},
		{sep + sep, nil},
		{"x.yammm/", []schema.Option{synthetic}},
		{"x.yammm/.", []schema.Option{synthetic}},
		{".", []schema.Option{onDisk}},
		{"..", []schema.Option{onDisk}},
		{"sub" + sep + "..", []schema.Option{onDisk}},
		{"sub" + sep + ".." + sep + "..", []schema.Option{onDisk}},
		{"sub/x/..", []schema.Option{synthetic}},
	}
	if volume := filepath.VolumeName(root); volume != "" {
		rows = append(rows, row{volume, nil})
	}
	for _, row := range rows {
		err := load(row.key, row.opts...)
		require.Error(t, err, "key %q loaded", row.key)
		assert.Contains(t, err.Error(), "names a directory, not a file", row.key)
	}
}

const doesNotPrint = "holds a character that does not print"

func TestSyntheticIdentity_EveryDoorRefusesACharacterThatDoesNotPrint(t *testing.T) {
	t.Parallel()
	src := []byte(sASchema)
	for _, bad := range []string{"\u202e", "\u2066", "\u200e", "\x00", "\n"} {
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"a" + bad + ".yammm": src}, "a"+bad+".yammm",
				schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
		})
		require.Error(t, diagnostictest.Err(res), "key %q", bad)
		assert.Contains(t, firstError(res), doesNotPrint, "key %q", bad)
		_, msg := loadUnderRoot(t, "embedded://a"+bad+"b")
		assert.Contains(t, msg, "WithSyntheticRoot(", "root %q", bad)
		_, res = diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadString(t.Context(), string(src), "s"+bad+".yammm", schema.WithWarnings(warn))
		})
		require.Error(t, diagnostictest.Err(res), "LoadString name %q", bad)
		assert.Contains(t, firstError(res), doesNotPrint, "LoadString name %q", bad)
		// A control character is refused on the import path's text, before the key it would make is judged.
		_, err := module.SyntheticImportKey("main.yammm", "./a"+bad+"b")
		if first, _ := utf8.DecodeRuneInString(bad); unicode.IsControl(first) {
			require.ErrorContains(t, err, "control character", "SyntheticImportKey %q", bad)
		} else {
			require.ErrorIs(t, err, location.ErrUnprintableSourceID, "SyntheticImportKey %q", bad)
		}
	}
}

// The local type has no extends clause, which would defer the primary-key check, and no alias-typed primary.
func TestLoad_UnresolvableImportAndLocalSemanticError_BothReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as g
type NoKey { name String }`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_RESOLVE: 1,
		schema.E_NO_PRIMARY_KEY: 1,
	})
}

// A load judged on any error collected so far, and not on those it contributed, would blame the clean import
// for its sibling's failure.
func TestLoad_BrokenAndCleanImports_NoFalseUpstreamFail(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as g
import "./fine" as f
type Holder {
	id String primary
	--> REL (one) f.Ok
}`),
		"fine.yammm": []byte(`schema "fine"
type Ok { id String primary }`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_RESOLVE: 1,
		schema.E_UPSTREAM_FAIL:  0,
		schema.E_UNKNOWN_TYPE:   0,
	})
}

func TestLoad_FailingImportCompile_LocalErrorsStillReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./broken" as b
type LocalNoKey { name String }`),
		"broken.yammm": []byte(`schema "broken"
type RemoteNoKey { name String }`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_NO_PRIMARY_KEY: 2,
		schema.E_UPSTREAM_FAIL:  1,
	})

	// The two primary-key errors must live in different sources: one in the imported file, one in the entry.
	var pkSources []string
	for issue := range res.Issues() {
		if issue.Code() == schema.E_NO_PRIMARY_KEY {
			pkSources = append(pkSources, issue.Span().Source.String())
		}
	}
	require.Len(t, pkSources, 2)
	assert.NotEqual(t, pkSources[0], pkSources[1], "each primary-key error names its own source")
}

// D's own diagnostic appears once, while each importer gets its own E_UPSTREAM_FAIL at its own declaration.
func TestLoad_DiamondBrokenImport_DiagnosticsExactlyOnce(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./b" as b
import "./c" as c
type Thing { id String primary }`),
		"b.yammm": []byte(`schema "b"
import "./d" as d
type ThingB { id String primary }`),
		"c.yammm": []byte(`schema "c"
import "./d" as d
type ThingC { id String primary }`),
		"d.yammm": []byte(brokenSchema),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_NO_PRIMARY_KEY: 1,
		schema.E_UPSTREAM_FAIL:  4,
	})

	// Two of the upstream failures belong to the entry (its B and C declarations), and two to B and C (their
	// D declarations).
	entryUpstream := 0
	for issue := range res.Issues() {
		if issue.Code() == schema.E_UPSTREAM_FAIL && strings.HasSuffix(issue.Span().Source.String(), "main.yammm") {
			entryUpstream++
		}
	}
	assert.Equal(t, 2, entryUpstream, "one upstream failure per direct import: %v", res)
}

// The declaration error is a duplicate alias over two resolvable files.
func TestLoad_DeclErrorAndSemanticError_CrossPhaseBothReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./a" as x
import "./b" as x
type NoKey { name String }`),
		"a.yammm": []byte(`schema "a"`),
		"b.yammm": []byte(`schema "b"`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_DUPLICATE_IMPORT: 1,
		schema.E_NO_PRIMARY_KEY:   1,
	})
}

// Collection goes on past the default limit of 100 and counts what it drops.
func TestLoad_IssueLimit_TruncationObservable(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("schema \"many\"\n")
	for i := range 150 {
		fmt.Fprintf(&b, "type NoKey%03d { name String }\n", i)
	}

	res := loadErr(t, b.String())

	assert.True(t, res.LimitReached(), "the default cap must be reported as reached")
	assert.Equal(t, 100, res.Len())
	assert.Equal(t, 50, res.DroppedCount(), "the overflow is counted")
}

// Each Integer[-_, N] property draws a parse Warning. Every warning reaches the callback, past the hundred
// failures the error holds.
func TestLoad_WarningsTakeNoFailureSlot(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	src.WriteString(mainOrphanHead)
	for i := range 101 {
		fmt.Fprintf(&src, "\tn%d Integer[-_, 5]\n", i)
	}
	src.WriteString("}")
	warnings := 0
	s, err := schema.LoadString(t.Context(), src.String(), "main.yammm",
		schema.WithWarnings(func(issue diagnostic.Issue) {
			if issue.Code() == schema.E_INVALID_CONSTRAINT {
				warnings++
			}
		}))

	require.True(t, s.IsZero(), "a schema with an error must fail its load")
	re, ok := errors.AsType[*diagnostic.ResultError](err)
	require.True(t, ok, "err = %v; want a *diagnostic.ResultError", err)
	require.ErrorIs(t, err, schema.E_NO_PRIMARY_KEY)
	assert.Equal(t, 1, re.Result.Len())
	assert.False(t, re.Result.LimitReached(), "the error = %v; want the one E_NO_PRIMARY_KEY, nothing dropped", re.Result)
	assert.Equal(t, 101, warnings)
}

// Each case pairs a defect from one completion phase with an unrelated defect from another.
func TestLoad_CrossPhaseAccumulation(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		source string
		want   map[diagnostic.Code]int
	}{
		"duplicate type and missing primary key": {
			source: `schema "main"
type Dup { id String primary }
type Dup { id UUID primary }
type NoKey { name String }`,
			want: map[diagnostic.Code]int{schema.E_DUPLICATE_TYPE: 1, schema.E_NO_PRIMARY_KEY: 1},
		},
		"duplicate datatype and missing primary key": {
			source: `schema "main"
type Money = String[3,3]
type Money = Integer
type NoKey { name String }`,
			want: map[diagnostic.Code]int{schema.E_DUPLICATE_TYPE: 1, schema.E_NO_PRIMARY_KEY: 1},
		},
		"list edge property and missing primary key": {
			source: `schema "main"
type A {
	id String primary
	--> REL (one) B { tags List<String> }
}
type B { id String primary }
type NoKey { name String }`,
			want: map[diagnostic.Code]int{schema.E_INVALID_EDGE_PROPERTY_TYPE: 1, schema.E_NO_PRIMARY_KEY: 1},
		},
		"rejected primary type and missing primary key": {
			// The rejected primary draws exactly one diagnostic, and the absence report belongs to the type
			// that declares no key.
			source: `schema "main"
type Bad { id Integer primary }
type NoKey { name String }`,
			want: map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_NO_PRIMARY_KEY: 1},
		},
		"collision, unknown relation target, and bad invariant": {
			source: `schema "main"
type T {
	id String primary
	thing String
	--> THING (one) Nope
}
type V {
	id String primary
	! "check" missing_prop > 0
}`,
			want: map[diagnostic.Code]int{
				schema.E_PROPERTY_RELATION_COLLISION: 1,
				schema.E_UNKNOWN_TYPE:                1,
				schema.E_UNKNOWN_PROPERTY:            1,
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadErr(t, tc.source)
			wantCounts(t, res, tc.want)
		})
	}
}

// Rejected imports are never probed, so no E_IMPORT_RESOLVE appears, and references through their aliases
// defer.
func TestLoadString_ImportsDisallowed_OtherDiagnosticsStillReported(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
import "./imp" as imp
import "./imp2" as imp2
type NoKey { name String }
type Keyed extends imp.X { id String primary }`)

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_NOT_ALLOWED: 1,
		schema.E_NO_PRIMARY_KEY:     1,
		schema.E_UNKNOWN_TYPE:       0,
		schema.E_IMPORT_RESOLVE:     0,
	})

	for issue := range res.Issues() {
		if issue.Code() != schema.E_IMPORT_NOT_ALLOWED {
			continue
		}
		assert.Equal(t, 2, issue.Span().Start.Line, "the first import declaration")
		var importCount string
		for _, d := range issue.Details() {
			if d.Key == diagnostic.DetailKeyImportCount {
				importCount = d.Value
			}
		}
		assert.Equal(t, "2", importCount)
	}
}

func TestLoad_ACancellationJoinsTheFailuresPastTheLimit(t *testing.T) {
	t.Parallel()
	var a strings.Builder
	a.WriteString("schema \"a\"\n")
	for i := range 150 {
		fmt.Fprintf(&a, "type NoKey%03d { name String }\n", i)
	}
	sources := map[string][]byte{
		"main.yammm": []byte("schema \"main\"\nimport \"./a\" as a\nimport \"./b\" as b\ntype T { id String primary }\n"),
		"a.yammm":    []byte(a.String()),
		"b.yammm":    []byte("schema \"b\"\ntype U { id String primary }\n"),
	}
	load := func(ctx context.Context) error {
		_, err := schema.LoadSourcesWithEntry(ctx, sources, "main.yammm", schema.WithSyntheticRoot("embedded://p"))
		return err
	}
	total := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _ = load(ctx) })
	afterFailures, pastLimit := 0, 0
	for n := range total {
		err := load(yammmtest.NewCheckContext(t.Context(), n+1))
		require.ErrorIs(t, err, diagnostic.E_CONTEXT_CANCELLED, "%d", n+1)
		res := diagnostictest.Failures(t, err)
		counts := res.SeverityCounts()
		if counts.Errors == 0 {
			continue
		}
		afterFailures++
		kept := min(counts.Errors, 100)
		if counts.Errors > 100 {
			pastLimit++
		}
		assert.Equal(t, 1, counts.Fatal, "check %d", n+1)
		assert.Equal(t, kept+1, res.Len(), "check %d", n+1)
		assert.Equal(t, counts.Errors-kept, res.DroppedCount(), "check %d", n+1)
		stored := false
		for issue := range res.Issues() {
			stored = stored || issue.Code() == diagnostic.E_CONTEXT_CANCELLED
		}
		assert.True(t, stored, "check %d: the cancellation was not kept among %d stored failures", n+1, res.Len())
	}
	require.NotZero(t, afterFailures, "no cancellation came after a failure: the fixture is vacuous")
	require.NotZero(t, pastLimit, "no cancellation came past the limit: the fixture is vacuous")
}

// In one completion, the entry's union invariants would read two types of one name as one.
func TestLoad_ASecondSchemaOfOneNameIsRefusedBeforeCompletion(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm":  []byte(oneNameEntry),
		"lib/s.yammm": []byte(oneNameLib),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	var re *diagnostic.ResultError
	require.ErrorAs(t, err, &re, "load: %v, want a *diagnostic.ResultError", err)
	codes := slices.Collect(func(yield func(diagnostic.Code) bool) {
		for issue := range re.Result.Issues() {
			if !yield(issue.Code()) {
				return
			}
		}
	})
	require.Equal(t, []diagnostic.Code{schema.E_DUPLICATE_SCHEMA}, codes)
	for issue := range re.Result.Issues() {
		assert.Equal(t, 1, issue.Span().Start.Line, "the entry's schema declaration")
	}
}

func TestImportPath_RelativeImportBindsItsFile(t *testing.T) {
	dir := t.TempDir()
	writeHostPathFile(t, filepath.Join(dir, "helper.yammm"), helperSchema)
	writeHostPathFile(t, filepath.Join(dir, "main.yammm"), "schema \"main\"\n\nimport \"./helper\" as helper\n\ntype Person extends helper.Base {\n\tname String required\n}\n")
	s, err := schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithModuleRoot(dir))
	require.NoError(t, err)

	imports := slices.Collect(s.Imports())
	require.Len(t, imports, 1)
	assert.Equal(t, "./helper", imports[0].Path())
}

// The extension is added before the path is resolved, so the link does not decide which schema the import
// binds.
func TestImportPath_RelativeImportBesideALinkOfItsBareName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for _, name := range []string{"helper", "decoy"} {
		writeHostPathFile(t, filepath.Join(dir, name+".yammm"), "schema \""+name+"\"\n\ntype Base {\n\tid UUID primary\n}\n")
	}
	require.NoError(t, os.Mkdir(filepath.Join(dir, "decoy"), 0o750))
	if err := os.Symlink("decoy", filepath.Join(dir, "helper")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	writeHostPathFile(t, filepath.Join(dir, "main.yammm"), "schema \"main\"\n\nimport \"./helper\" as helper\n\ntype Person extends helper.Base {\n}\n")

	mainSchema, res := schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithModuleRoot(dir))
	require.NoError(t, res)
	got := slices.Collect(mainSchema.Imports())[0].ResolvedSourceID()
	want, err := location.SourceIDFromPath(canonicalPath(t, filepath.Join(dir, "helper.yammm")))
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestImportPath_RelativeImportNotFound(t *testing.T) {
	dir := t.TempDir()
	writeHostPathFile(t, filepath.Join(dir, "main.yammm"), "schema \"main\"\n\nimport \"./nonexistent\" as alias\n\ntype Person {\n\tname String primary\n}\n")
	s, err := schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithModuleRoot(dir))
	require.Error(t, err)
	assert.True(t, s.IsZero(), "s.IsZero() is false")
	assert.ErrorIs(t, err, schema.E_IMPORT_RESOLVE, "should emit E_IMPORT_RESOLVE when import not found")
}

func TestImportPath_ParentDirectoryImport(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	require.NoError(t, os.Mkdir(sub, 0o750))
	writeHostPathFile(t, filepath.Join(dir, "helper.yammm"), helperSchema)
	writeHostPathFile(t, filepath.Join(sub, "main.yammm"), "schema \"main\"\n\nimport \"../helper\" as helper\n\ntype Person extends helper.Base {\n\tname String required\n}\n")
	s, res := schema.Load(t.Context(), filepath.Join(sub, "main.yammm"), schema.WithModuleRoot(dir))
	require.NoError(t, res)
	require.False(t, s.IsZero(), "s.IsZero() is true")
}

// The body is deliberately incomplete: one that completes cleanly cannot tell a load that stopped early from
// one that ran completion and found nothing.
func TestLoad_NoSchemaNameStopsBeforeCompletion(t *testing.T) {
	t.Parallel()

	const src = "type Alpha {\n\tid Missing\n\tname String required\n}\n"

	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(context.Background(), src, "headerless.yammm", schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "a source with no schema name must not produce a schema")

	var codes []string
	for iss := range res.Issues() {
		codes = append(codes, iss.Code().String())
		assert.Equal(t, schema.E_SYNTAX, iss.Code(), iss.Message())
	}
	assert.Len(t, codes, 1)
	assert.Contains(t, strings.Join(codes, ","), "E_SYNTAX", "%v", codes)
}

func TestLoad_ACancelledLoadReadsAsTheContextsError(t *testing.T) {
	t.Parallel()
	sources := map[string][]byte{
		"main.yammm": []byte("schema \"main\"\nimport \"./a\" as a\ntype T { id String primary --> L (one) a.A }\n"),
		"a.yammm":    []byte(aSchema),
	}
	dir := t.TempDir()
	for name, source := range sources {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), source, 0o600))
	}
	for name, load := range map[string]func(ctx context.Context) (schema.Schema, error){
		"Load": func(ctx context.Context) (schema.Schema, error) {
			return schema.Load(ctx, filepath.Join(dir, "main.yammm"))
		},
		"LoadString": func(ctx context.Context) (schema.Schema, error) {
			return schema.LoadString(ctx, string(sources["a.yammm"]), "a.yammm")
		},
		"LoadSourcesWithEntry": func(ctx context.Context) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(ctx, sources, "main.yammm")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error {
				_, err := load(ctx)
				return err
			})
		})
	}
}

// danglingSources are the reference positions a qualified name can occupy. No import declares the alias
// "nope", so no link step can ever supply it.
var danglingSources = map[string]string{
	"extends": `schema "d"

type Base extends nope.Missing {
	id String primary
}
`,
	"relation target": `schema "d"

type Base {
	id String primary
	--> LINKS (_) nope.Missing
}
`,
	"composition target": `schema "d"

type Base {
	id String primary
	*-> PARTS (many) nope.Missing
}
`,
	"qualified datatype": `schema "d"

type Base {
	id String primary
	weight nope.Grams
}
`,
}

// No public entry point seals a schema carrying a dangling qualified reference, which the adapter and
// instance layers rely on.
func TestDanglingQualifiedReference_UnreachableThroughEveryEntryPoint(t *testing.T) {
	t.Parallel()

	for position, src := range danglingSources {
		t.Run(position, func(t *testing.T) {
			t.Parallel()

			t.Run("LoadString", func(t *testing.T) {
				t.Parallel()
				s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.LoadString(t.Context(), src, "d.yammm", schema.WithWarnings(warn))
				})
				assertRejected(t, s, result)
			})

			t.Run("LoadSourcesWithEntry", func(t *testing.T) {
				t.Parallel()
				s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.LoadSourcesWithEntry(t.Context(),
						map[string][]byte{"d.yammm": []byte(src)}, "d.yammm", schema.WithModuleRoot("."), schema.WithWarnings(warn))
				})
				assertRejected(t, s, result)
			})

			t.Run("Load", func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				path := filepath.Join(dir, "d.yammm")
				require.NoError(t, os.WriteFile(path, []byte(src), 0o600))
				s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), path, schema.WithWarnings(warn))
				})
				assertRejected(t, s, result)
			})
		})
	}
}

func assertRejected(t *testing.T, s schema.Schema, result diagnostic.Result) {
	t.Helper()
	assert.True(t, s.IsZero(), "a dangling qualified reference sealed into a schema")
	require.Error(t, diagnostictest.Err(result))
	var codes []string
	for issue := range result.Issues() {
		codes = append(codes, issue.Code().String())
	}
	assert.Contains(t, codes, schema.E_UNKNOWN_TYPE.String())
}

// The parser values are built once and shared by every call, and each call has its own loader and collector.
// The test means something only under -race.
func TestLoadString_ConcurrentCallsAreSafe(t *testing.T) {
	t.Parallel()

	sources := []string{
		"schema \"a\"\ntype Alpha {\n\tid String primary\n\tname String required\n}\n",
		"schema \"b\"\ntype Beta {\n\tid UUID primary\n\tscore Float[0.0, 1.0]\n\t! \"in range\" score >= 0.0\n}\n",
		"schema \"c\"\ntype Gamma {\n\tid String primary\n\tstate Enum[\"on\", \"off\"] @index\n\t@@index(id, state)\n}\n",
		// A source that fails, so the recovery and diagnostic paths run concurrently too.
		"schema \"d\"\ntype Delta {\n\tid String primary\n\tbroken Integer[0x10, 5]\n}\n",
	}

	const goroutines = 16
	const iterations = 25

	var wg sync.WaitGroup
	for i := range goroutines {
		wg.Go(func() {
			src := sources[i%len(sources)]
			for range iterations {
				s, err := schema.LoadString(context.Background(), src, "concurrent.yammm")
				if !assert.Equal(t, s.IsZero(), err != nil, "a load of %q returns a schema or an error: %v", src, err) {
					return
				}
			}
		})
	}
	wg.Wait()
}

// A race in the shared parsers could corrupt one call's tree without failing it.
func TestLoadString_ConcurrentCallsAgree(t *testing.T) {
	t.Parallel()

	const src = "schema \"agree\"\n" +
		"type Doc = String[1, 40]\n" +
		"type Alpha {\n\tid Doc primary\n\ttags List<String>\n\t--> PEER (one) Beta\n}\n" +
		"type Beta {\n\tid String primary\n}\n"

	want, err := schema.LoadString(context.Background(), src, "agree.yammm")
	require.False(t, want.IsZero(), "fixture does not load: %v", err)
	wantHash := schema.StructuralHash(want)

	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 25 {
				got, err := schema.LoadString(context.Background(), src, "agree.yammm")
				if !assert.False(t, got.IsZero(), "%v", err) || !assert.Equal(t, wantHash, schema.StructuralHash(got)) {
					return
				}
			}
		})
	}
	wg.Wait()
}

func sourcesOf(texts map[string]string) map[string][]byte {
	out := make(map[string][]byte, len(texts))
	for k, v := range texts {
		out[k] = []byte(v)
	}
	return out
}

func assertOneSchemaNameClash(t *testing.T, res diagnostic.Result, name string) {
	t.Helper()
	issues := slices.Collect(res.Issues())
	require.Error(t, diagnostictest.Err(res))
	require.Len(t, issues, 1)
	require.Equal(t, schema.E_DUPLICATE_SCHEMA, issues[0].Code())
	require.Equal(t, diagnostic.Error, issues[0].Severity())
	assert.Contains(t, issues[0].Details(), (diagnostic.Detail{Key: diagnostic.DetailKeySchemaName, Value: name}))
}

const (
	geoA = "schema \"geo\"\n\ntype Region {\n\ta_id String primary\n}\n"
	geoB = "schema \"geo\"\n\ntype Region {\n\tb_id String primary\n}\n"
	xSrc = "schema \"x\"\n\nimport \"./geo_a.yammm\" as g\n\ntype Xt {\n\tx_id String primary\n\t--> TO (one) g.Region\n}\n"
)

// A $defs key, a generated Go name and the structural hash each name a closure member by its schema name.
func TestLoad_RefusesAClosureThatDeclaresOneSchemaNameTwice(t *testing.T) {
	t.Parallel()

	load := func(mainName, geoImport string) (schema.Schema, diagnostic.Result) {
		main := "schema \"" + mainName + "\"\n\nimport \"./x.yammm\" as x\nimport \"./" + geoImport + "\" as geo\n\ntype M {\n\tm_id String primary\n\t--> TO (one) geo.Region\n}\n"
		return diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(context.Background(), sourcesOf(map[string]string{
				"main.yammm": main, "x.yammm": xSrc, "geo_a.yammm": geoA, "geo_b.yammm": geoB,
			}), "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."), schema.WithWarnings(warn))
		})
	}

	t.Run("two imports", func(t *testing.T) {
		t.Parallel()
		s, res := load("main", "geo_b.yammm")
		require.True(t, s.IsZero(), "a closure holding geo_a.yammm and geo_b.yammm, both schema geo, loaded")
		// The second declaration is the refused one, and its importer reports the failed import as it does
		// for any other.
		var got []string
		for issue := range res.Issues() {
			got = append(got, fmt.Sprintf("%s %s:%d", issue.Code(), filepath.Base(issue.Span().Source.String()), issue.Span().Start.Line))
		}
		yammmtest.Diff(t, []string{"E_DUPLICATE_SCHEMA geo_b.yammm:1", "E_UPSTREAM_FAIL main.yammm:4"}, got)
	})
	t.Run("the entry and an import", func(t *testing.T) {
		t.Parallel()
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(context.Background(), sourcesOf(map[string]string{
				"main.yammm":  "schema \"geo\"\n\nimport \"./geo_a.yammm\" as a\n\ntype M {\n\tm_id String primary\n}\n",
				"geo_a.yammm": geoA,
			}), "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."), schema.WithWarnings(warn))
		})
		require.True(t, s.IsZero(), "a closure declaring the schema name geo twice loaded")
		assertOneSchemaNameClash(t, res, "geo")
	})
	t.Run("the entry and a transitive import", func(t *testing.T) {
		t.Parallel()
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(context.Background(), sourcesOf(map[string]string{
				"main.yammm":  "schema \"geo\"\n\nimport \"./x.yammm\" as x\n\ntype M {\n\tm_id String primary\n}\n",
				"x.yammm":     xSrc,
				"geo_a.yammm": geoA,
			}), "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."), schema.WithWarnings(warn))
		})
		require.True(t, s.IsZero(), "a closure declaring the schema name geo twice loaded")
		assertOneSchemaNameClash(t, res, "geo")
	})

	s, res := load("main", "geo_a.yammm")
	assert.False(t, s.IsZero(), "a closure reaching one geo by two paths is refused: %v", res)
	assert.NoError(t, diagnostictest.Err(res))
}

func TestLoad_ASchemaOfATakenNameIsRefusedWhateverElseItDraws(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, second string
		own          diagnostic.Code
	}{
		{"a syntax error", "schema \"X\"\ntype B { id String primary\n $$$ }\n", schema.E_SYNTAX},
		{"a failed import", "schema \"X\"\nimport \"./missing\"\ntype B { id String primary }\n", schema.E_IMPORT_RESOLVE},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sourcesOf(map[string]string{
					"main.yammm": "schema \"m\"\nimport \"./a\"\nimport \"./b\"\ntype T { id String primary }\n",
					"a.yammm":    "schema \"X\"\ntype A { id String primary }\n",
					"b.yammm":    row.second,
				}), "main.yammm", schema.WithModuleRoot(t.TempDir()), schema.WithWarnings(warn))
			})
			require.True(t, s.IsZero(), "the load succeeded")
			counts := codeCounts(res)
			assert.Equal(t, 1, counts[schema.E_DUPLICATE_SCHEMA], "%v %s", res, row.own)
			assert.NotZero(t, counts[row.own], "%v %s", res, row.own)
			assert.Equal(t, 1, counts[schema.E_UPSTREAM_FAIL], "%v %s", res, row.own)
		})
	}
}

// mainImporting returns a schema "main" that imports path as d.
func mainImporting(path string) string {
	return mainImportHead + path + "\" as d\n\ntype T {\n\tid String primary\n}\n"
}

// countyImporting returns a schema "app" whose County relates to the Region of the schema path imports.
func countyImporting(path string) string {
	return "schema \"app\"\n\nimport \"" + path + "\" as core\n\ntype County {\n\tfips String primary\n\t--> IN_REGION (one) core.Region\n}\n"
}

// Arbitrary input must never panic, and a zero schema without error diagnostics is a contract violation.
func FuzzLoadString(f *testing.F) {
	seeds := []string{
		`schema "test"`,
		"schema \"test\"\n\ntype Person {\n\tid String primary\n\tname String required\n}\n",
		"schema \"test\"\ntype Thing {\n\tvalue Float[0.0, 100.0]\n}",
		"schema \"test\"\ntype Thing {\n\tstatus Enum[\"A\", \"B\"]\n}",
		"schema \"test\"\ntype Thing {\n\tcode Pattern[/^[A-Z]+$/]\n}",
		"schema \"test\"\ntype Thing {\n\ttags List[String]\n}",
		"schema \"test\"\ntype Thing {\n\tembedding Vector[128]\n}",
		"schema \"main\"\nimport \"./parts\" as parts\n",
		"schema \"test\"\ntype Sub extends Base {\n\tid String primary\n}\ntype Base {\n\tname String\n}",
		"schema \"test\"\ntype Person {\n\tid String primary\n\t--> EMPLOYER (one) Company\n}\ntype Company {\n\tid String primary\n}",
		"schema \"test\"\ntype Car {\n\tid String primary\n\t*-> WHEELS (many) Wheel\n}\npart type Wheel {\n\tid String primary\n}",
		"schema \"test\"\ntype ShortName = String[1, 50]",
		"schema \"test\"\ntype Person {\n\tid String primary\n\tage Integer\n\tinvariant \"adult\" age >= 18\n}",
		"schema \"\x00\"",
		"schema",
		"",
		"type Orphan {}",
		"schema \"test\"\ntype Broken {\n\tid Unknown primary\n}",
		"schema \"test\"\ntype Trade {\n\tid String primary\n\tstate String @index\n\tembedding Vector[8] @vector(cosine)\n\tseen Timestamp @writeOnce\n\t@@index(id, state)\n}",
		"schema \"test\"\ntype Trade {\n\tid String primary\n\tx String @index()\n}",
		"schema \"test\"\ntype Trade {\n\tid String primary\n\t@@index(ghost)\n}",
		"schema \"test\"\ntype Trade {\n\tid String primary\n\tx String @index @index\n}",

		// An alias target that names its own type, and a modifier ambiguous with the next property.
		`schema""type A=A`,
		"schema \"0000\"  type A000000{ a00 A00000 primary A} ",

		// A pipeline arrow at end of input, in all three spellings. Nothing else in the tree pins it.
		"type A{!00->",
		"type A{!0->",
		`schema "s" type A { ! "m" x->`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, src string) {
		s, err := schema.LoadString(t.Context(), src, "fuzz.yammm")
		assert.Equal(t, s.IsZero(), err != nil, "a load of %q returns a schema or an error: %v", src, err)
	})
}
