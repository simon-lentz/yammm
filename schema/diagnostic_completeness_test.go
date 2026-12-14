package schema_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func codeCounts(res diag.Result) map[diag.Code]int {
	counts := make(map[diag.Code]int)
	for issue := range res.Issues() {
		counts[issue.Code()]++
	}
	return counts
}

// wantCounts asserts an exact issue count for every code in want, and that the result holds no other issue.
func wantCounts(t *testing.T, res diag.Result, want map[diag.Code]int) {
	t.Helper()
	counts := codeCounts(res)
	total := 0
	for code, n := range want {
		total += n
		if got := counts[code]; got != n {
			t.Errorf("code %s: got %d, want %d\n%v", code, got, n, res)
		}
	}
	if res.Len() != total {
		t.Errorf("issue count: got %d, want exactly %d\n%v", res.Len(), total, res)
	}
}

func loadSourcesErr(t *testing.T, sources map[string][]byte) diag.Result {
	t.Helper()
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm", schema.WithModuleRoot(t.TempDir()), schema.WithWarnings(warn))
	})
	if !s.IsZero() {
		t.Fatalf("load should fail, got schema %q", s.Name())
	}
	if diagtest.Err(res) == nil {
		t.Fatal("load should produce error diagnostics")
	}
	return res
}

// loadStringErr does not reuse loadErr, which is testify-based: depguard keeps this file testify-free.
func loadStringErr(t *testing.T, source string) diag.Result {
	t.Helper()
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), source, "main.yammm", schema.WithWarnings(warn))
	})
	if !s.IsZero() {
		t.Fatalf("load should fail, got schema %q", s.Name())
	}
	if diagtest.Err(res) == nil {
		t.Fatal("load should produce error diagnostics")
	}
	return res
}

func TestLoad_TwoUnresolvableImports_BothReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost_one" as g1
import "./ghost_two" as g2
type Thing { id String primary }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_RESOLVE: 2,
	})
}

// The local type has no extends clause, which would defer the primary-key check, and no alias-typed primary.
func TestLoad_UnresolvableImportAndLocalSemanticError_BothReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as g
type NoKey { name String }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_RESOLVE: 1,
		diag.E_NO_PRIMARY_KEY: 1,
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

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_RESOLVE: 1,
		diag.E_UPSTREAM_FAIL:  0,
		diag.E_UNKNOWN_TYPE:   0,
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

	wantCounts(t, res, map[diag.Code]int{
		diag.E_NO_PRIMARY_KEY: 2,
		diag.E_UPSTREAM_FAIL:  1,
	})

	// The two primary-key errors must live in different sources: one in the imported file, one in the entry.
	var pkSources []string
	for issue := range res.Issues() {
		if issue.Code() == diag.E_NO_PRIMARY_KEY {
			pkSources = append(pkSources, issue.Span().Source.String())
		}
	}
	if len(pkSources) == 2 && pkSources[0] == pkSources[1] {
		t.Errorf("primary-key errors should be attributed to their own sources, both landed in %q", pkSources[0])
	}
}

// Both local types carry their own primary keys, so the import error is the only legitimate issue.
func TestLoad_FailedImport_ReferenceCascadeSuppressed(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as other
type Local extends other.X { id String primary }
type Holder {
	id String primary
	--> REL (one) other.Y
}`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_RESOLVE: 1,
		diag.E_UNKNOWN_TYPE:   0,
	})
}

// The third import's alias collides with a local datatype name.
func TestLoad_DuplicateAliasAndDatatypeCollision_BothReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./a" as x
import "./b" as x
import "./c" as Money
type Money = String[3,3]
type Thing { id String primary }`),
		"a.yammm": []byte(`schema "a"`),
		"b.yammm": []byte(`schema "b"`),
		"c.yammm": []byte(`schema "c"`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_DUPLICATE_IMPORT:       1,
		diag.E_IMPORT_ALIAS_COLLISION: 1,
	})
}

func TestLoad_CollisionRejectedAlias_ReferencesDeferred(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as Money
type Money = String[3,3]
type Holder {
	id String primary
	pay Money.Code
	--> REL (one) Money.Item
}`),
		"other.yammm": []byte(`schema "other"
type Code = String[2,2]
type Item { id String primary }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_ALIAS_COLLISION: 1,
		diag.E_UNKNOWN_TYPE:           0,
	})
}

// The loader resolves the import before the completer rejects its alias. The referenced datatype is absent
// from the imported schema, so a reference resolved against that import would surface as E_UNKNOWN_TYPE.
func TestLoad_CollisionRejectedAlias_NotResolvedAgainstLoaderImport(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as Money
type Money = String[3,3]
type Holder {
	id String primary
	pay Money.NoSuchDatatype
}`),
		"other.yammm": []byte(`schema "other"
type Code = String[2,2]
type Item { id String primary }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_ALIAS_COLLISION: 1,
		diag.E_UNKNOWN_TYPE:           0,
	})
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
		"d.yammm": []byte(`schema "d"
type Broken { name String }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_NO_PRIMARY_KEY: 1,
		diag.E_UPSTREAM_FAIL:  4,
	})

	// Two of the upstream failures belong to the entry (its B and C declarations), and two to B and C (their
	// D declarations).
	entryUpstream := 0
	for issue := range res.Issues() {
		if issue.Code() == diag.E_UPSTREAM_FAIL && strings.HasSuffix(issue.Span().Source.String(), "main.yammm") {
			entryUpstream++
		}
	}
	if entryUpstream != 2 {
		t.Errorf("the entry reports one upstream failure per direct import: got %d, want 2\n%v", entryUpstream, res)
	}
}

// Declarations are checked in source order, so the later one is always the one blamed.
func TestLoad_SameFileTwoSpellings_SingleDuplicateReport(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./a" as x
import "./a.yammm" as y
type Thing { id String primary }`),
		"a.yammm": []byte(`schema "a"`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_DUPLICATE_IMPORT: 1,
	})

	for issue := range res.Issues() {
		if issue.Code() != diag.E_DUPLICATE_IMPORT {
			continue
		}
		if got := issue.Span().Start.Line; got != 3 {
			t.Errorf("blamed declaration line: got %d, want 3 (the later declaration, independent of map order)", got)
		}
		details := make(map[string]string)
		for _, d := range issue.Details() {
			details[d.Key] = d.Value
		}
		if details[diag.DetailKeyFirstAlias] != "x" {
			t.Errorf("first_alias detail: got %q, want %q (the earlier declaration is the kept one)", details[diag.DetailKeyFirstAlias], "x")
		}
		if details[diag.DetailKeyDuplicateAlias] != "y" {
			t.Errorf("duplicate_alias detail: got %q, want %q (the later declaration is the duplicate)", details[diag.DetailKeyDuplicateAlias], "y")
		}
	}
}

// A compile failure keeps its resolved SourceID, so the duplicate check sees the collision in the same pass.
func TestLoad_SameBrokenFileTwoSpellings_DuplicateStillReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./d" as d1
import "./d.yammm" as d2
type Thing { id String primary }`),
		"d.yammm": []byte(`schema "d"
type Broken { name String }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_NO_PRIMARY_KEY:   1, // d.yammm's own defect, reported once
		diag.E_UPSTREAM_FAIL:    2, // one per importing declaration
		diag.E_DUPLICATE_IMPORT: 1, // the two spellings name the same file
	})
}

// The control is [TestLoad_QualifiedExtends_UndefinedAlias_Errors], where the qualifier names no import at
// all.
func TestLoad_DeclaredButFailingImport_ExtendsDeferredNotUnknown(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as other
type Doc extends other.Base { id String primary }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_RESOLVE: 1,
		diag.E_UNKNOWN_TYPE:   0,
	})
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

	wantCounts(t, res, map[diag.Code]int{
		diag.E_DUPLICATE_IMPORT: 1,
		diag.E_NO_PRIMARY_KEY:   1,
	})
}

// The key, and an inherited property the invariant reads, may live in the unreachable parent.
func TestLoad_FailedImport_InvariantAndPrimaryKeySkipsCompose(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as other
type Child extends other.Parent {
	extra String
	! "inherited must be set" inherited_prop != ""
}`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_RESOLVE:   1,
		diag.E_UNKNOWN_PROPERTY: 0,
		diag.E_NO_PRIMARY_KEY:   0,
		diag.E_UNKNOWN_TYPE:     0,
	})
}

// The key's type is unknowable, not invalid, and the declared primary is not absent.
func TestLoad_FailedImport_AliasTypedPrimaryKeySuppressed(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as other
type Thing { id other.IdType primary }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_RESOLVE:           1,
		diag.E_INVALID_PRIMARY_KEY_TYPE: 0,
		diag.E_NO_PRIMARY_KEY:           0,
	})
}

// An undeclared local name has no import failure to defer to. A suppression keyed on mere unresolvedness
// would turn this failure into a clean load.
func TestLoad_UnknownNamePrimaryKey_StaysRejected(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type Thing { id Mystery primary }`)

	wantCounts(t, res, map[diag.Code]int{
		diag.E_UNKNOWN_TYPE:             1,
		diag.E_INVALID_PRIMARY_KEY_TYPE: 0,
		diag.E_NO_PRIMARY_KEY:           0,
	})
}

// Integer is not a permitted key type, and the type still declares a primary.
func TestLoad_NonKeyablePrimaryKey_NoAbsenceBlame(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type Thing { id Integer primary }`)

	wantCounts(t, res, map[diag.Code]int{
		diag.E_INVALID_PRIMARY_KEY_TYPE: 1,
		diag.E_NO_PRIMARY_KEY:           0,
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

	res := loadStringErr(t, b.String())

	if !res.LimitReached() {
		t.Error("the default cap must be reported as reached")
	}
	if res.Len() != 100 {
		t.Errorf("surviving issues: got %d, want the first hundred", res.Len())
	}
	if res.DroppedCount() != 50 {
		t.Errorf("dropped count: got %d, want 50 — the overflow is counted, not silently lost", res.DroppedCount())
	}
}

// Each Integer[-_, N] property draws a parse Warning. Every warning reaches the callback, past the hundred
// failures the error holds.
func TestLoad_WarningsTakeNoFailureSlot(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	src.WriteString("schema \"main\"\ntype Orphan {\n")
	for i := range 101 {
		fmt.Fprintf(&src, "\tn%d Integer[-_, 5]\n", i)
	}
	src.WriteString("}")
	warnings := 0
	s, err := schema.LoadString(t.Context(), src.String(), "main.yammm",
		schema.WithWarnings(func(issue diag.Issue) {
			if issue.Code() == diag.E_INVALID_CONSTRAINT {
				warnings++
			}
		}))

	if !s.IsZero() {
		t.Fatalf("a schema with an error must fail its load, got schema %q", s.Name())
	}
	re, ok := errors.AsType[*diag.ResultError](err)
	if !ok {
		t.Fatalf("err = %v; want a *diag.ResultError", err)
	}
	if !errors.Is(err, diag.E_NO_PRIMARY_KEY) || re.Result.Len() != 1 || re.Result.LimitReached() {
		t.Errorf("the error = %v; want the one E_NO_PRIMARY_KEY, nothing dropped", re.Result)
	}
	if warnings != 101 {
		t.Errorf("the callback received %d E_INVALID_CONSTRAINT warnings; want 101", warnings)
	}
}

// A last-write-wins resolution map would wire the kept import to the second file and report references valid
// only against the first.
func TestLoad_DuplicateAlias_KeepFirstBinding_NoFalseUnknown(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./a" as x
import "./b" as x
type Holder {
	id String primary
	--> REL (one) x.TypeA
}`),
		"a.yammm": []byte(`schema "a"
type TypeA { id String primary }`),
		"b.yammm": []byte(`schema "b"
type TypeB { id String primary }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_DUPLICATE_IMPORT: 1,
		diag.E_UNKNOWN_TYPE:     0,
	})
}

// References through the alias defer to the failed first binding and never resolve against the skipped second
// one.
func TestLoad_DuplicateAlias_FirstBindingFails_BothReportedDeferred(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as x
import "./b" as x
type Holder {
	id String primary
	--> REL (one) x.Anything
}`),
		"b.yammm": []byte(`schema "b"
type TypeB { id String primary }`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_RESOLVE:   1,
		diag.E_DUPLICATE_IMPORT: 1,
		diag.E_UNKNOWN_TYPE:     0,
	})
}

// Every descendant's merged property set carries the same inherited Property.
func TestLoad_InheritedRejectedPrimaryKey_ReportedOnce(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type Base { id Integer primary }
type C1 extends Base { a String }
type C2 extends Base { b String }`)

	wantCounts(t, res, map[diag.Code]int{
		diag.E_INVALID_PRIMARY_KEY_TYPE: 1,
		diag.E_NO_PRIMARY_KEY:           0,
	})
}

// Each case pairs a defect from one completion phase with an unrelated defect from another.
func TestLoad_CrossPhaseAccumulation(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		source string
		want   map[diag.Code]int
	}{
		"duplicate type and missing primary key": {
			source: `schema "main"
type Dup { id String primary }
type Dup { id UUID primary }
type NoKey { name String }`,
			want: map[diag.Code]int{diag.E_DUPLICATE_TYPE: 1, diag.E_NO_PRIMARY_KEY: 1},
		},
		"duplicate datatype and missing primary key": {
			source: `schema "main"
type Money = String[3,3]
type Money = Integer
type NoKey { name String }`,
			want: map[diag.Code]int{diag.E_DUPLICATE_TYPE: 1, diag.E_NO_PRIMARY_KEY: 1},
		},
		"list edge property and missing primary key": {
			source: `schema "main"
type A {
	id String primary
	--> REL (one) B { tags List<String> }
}
type B { id String primary }
type NoKey { name String }`,
			want: map[diag.Code]int{diag.E_INVALID_EDGE_PROPERTY_TYPE: 1, diag.E_NO_PRIMARY_KEY: 1},
		},
		"rejected primary type and missing primary key": {
			// The rejected primary draws exactly one diagnostic, and the absence report belongs to the type
			// that declares no key.
			source: `schema "main"
type Bad { id Integer primary }
type NoKey { name String }`,
			want: map[diag.Code]int{diag.E_INVALID_PRIMARY_KEY_TYPE: 1, diag.E_NO_PRIMARY_KEY: 1},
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
			want: map[diag.Code]int{
				diag.E_PROPERTY_RELATION_COLLISION: 1,
				diag.E_UNKNOWN_TYPE:                1,
				diag.E_UNKNOWN_PROPERTY:            1,
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadStringErr(t, tc.source)
			wantCounts(t, res, tc.want)
		})
	}
}

func TestLoad_AliasCycleAndMissingPrimaryKey_BothReported(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"

type A = List<B>

type B = List<A>

type NoKey {
	name String required
}
`)
	wantCounts(t, res, map[diag.Code]int{
		diag.E_INVALID_CONSTRAINT: 1,
		diag.E_NO_PRIMARY_KEY:     1,
	})
}

// Rejected imports are never probed, so no E_IMPORT_RESOLVE appears, and references through their aliases
// defer.
func TestLoadString_ImportsDisallowed_OtherDiagnosticsStillReported(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
import "./imp" as imp
import "./imp2" as imp2
type NoKey { name String }
type Keyed extends imp.X { id String primary }`)

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_NOT_ALLOWED: 1,
		diag.E_NO_PRIMARY_KEY:     1,
		diag.E_UNKNOWN_TYPE:       0,
		diag.E_IMPORT_RESOLVE:     0,
	})

	for issue := range res.Issues() {
		if issue.Code() != diag.E_IMPORT_NOT_ALLOWED {
			continue
		}
		if got := issue.Span().Start.Line; got != 2 {
			t.Errorf("rejection span line: got %d, want 2 (the first import declaration)", got)
		}
		var importCount string
		for _, d := range issue.Details() {
			if d.Key == diag.DetailKeyImportCount {
				importCount = d.Value
			}
		}
		if importCount != "2" {
			t.Errorf("import_count detail: got %q, want %q", importCount, "2")
		}
	}
}

// The declared import that failed stays silent here, since its import failure is the root cause.
func TestLoad_UnknownPropertyDatatype_FailsAtLoad(t *testing.T) {
	t.Parallel()

	t.Run("undeclared local name", func(t *testing.T) {
		t.Parallel()
		res := loadStringErr(t, `schema "main"
type Thing {
	id String primary
	a Mystery
}`)
		wantCounts(t, res, map[diag.Code]int{
			diag.E_UNKNOWN_TYPE: 1,
		})
	})

	t.Run("resolved import lacking the datatype", func(t *testing.T) {
		t.Parallel()
		res := loadSourcesErr(t, map[string][]byte{
			"main.yammm": []byte(`schema "main"
import "./other" as other
type Thing {
	id String primary
	a other.NoSuchType
}`),
			"other.yammm": []byte(`schema "other"
type Code = String[2,2]`),
		})
		wantCounts(t, res, map[diag.Code]int{
			diag.E_UNKNOWN_TYPE:   1,
			diag.E_IMPORT_RESOLVE: 0,
		})
	})

	t.Run("qualifier naming no declared import", func(t *testing.T) {
		t.Parallel()
		res := loadStringErr(t, `schema "main"
type Thing {
	id String primary
	a nope.SomeType
}`)
		wantCounts(t, res, map[diag.Code]int{
			diag.E_UNKNOWN_TYPE: 1,
		})
	})

	t.Run("declared but failed import stays deferred", func(t *testing.T) {
		t.Parallel()
		res := loadSourcesErr(t, map[string][]byte{
			"main.yammm": []byte(`schema "main"
import "./ghost" as other
type Thing {
	id String primary
	a other.Code
}`),
		})
		wantCounts(t, res, map[diag.Code]int{
			diag.E_IMPORT_RESOLVE: 1,
			diag.E_UNKNOWN_TYPE:   0,
		})
	})
}

func TestLoad_ImportedDatatype_Resolves(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as other
type Thing {
	id String primary
	code other.Code
}`),
		"other.yammm": []byte(`schema "other"
type Code = String[2,2]`),
	}, "main.yammm", schema.WithModuleRoot(t.TempDir()))
	if err != nil {
		t.Fatalf("a resolvable imported datatype must load cleanly: %v", err)
	}
	if s.IsZero() {
		t.Fatal("expected a non-zero schema")
	}
}

// A rejected declaration still claims the alias, so a repeat is a duplicate and not a second collision.
func TestLoad_RepeatedCollidingAlias_ReportedAsDuplicate(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./a" as Money
import "./b" as Money
type Money = String[3,3]
type Thing { id String primary }`),
		"a.yammm": []byte(`schema "a"`),
		"b.yammm": []byte(`schema "b"`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_IMPORT_ALIAS_COLLISION: 1,
		diag.E_DUPLICATE_IMPORT:       1,
	})
}

// The schema has no imports, so the qualifier can never resolve.
func TestLoad_QualifiedExtendsNamingNoImport_Errors(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "d"

type Person extends bogus.Base {
	name String primary
}
`)
	wantCounts(t, res, map[diag.Code]int{
		diag.E_UNKNOWN_TYPE: 1,
	})
}

func TestLoad_QualifiedRelationNamingNoImport_Errors(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "d"

type Person {
	name String primary
	--> EMPLOYER (_:one) bogus.Organization
}
`)
	wantCounts(t, res, map[diag.Code]int{
		diag.E_UNKNOWN_TYPE: 1,
	})
}

func TestLoad_QualifiedPropertyDatatypeNamingNoImport_Errors(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "d"

type Thing {
	id String primary
	code bogus.Code required
}
`)
	wantCounts(t, res, map[diag.Code]int{
		diag.E_UNKNOWN_TYPE: 1,
	})
}

func TestLoad_QualifiedPrimaryKeyNamingNoImport_SingleError(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "d"

type Thing {
	id bogus.IdType primary
}
`)
	wantCounts(t, res, map[diag.Code]int{
		diag.E_UNKNOWN_TYPE:             1,
		diag.E_INVALID_PRIMARY_KEY_TYPE: 0,
		diag.E_NO_PRIMARY_KEY:           0,
	})
}

// The datatype resolves once, however many properties reference it.
func TestLoad_DatatypeAliasChainToUnknown_ReportedOnce(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"

type X = List<Mystery>

type Thing {
	id String primary
	a X required
	b X required
}
`)
	wantCounts(t, res, map[diag.Code]int{
		diag.E_UNKNOWN_TYPE: 1,
	})
}

// Only a datatype's own resolution is reported once, so each property typed by an undeclared name reports.
func TestLoad_DistinctPropertiesSameUnknownDatatype_EachReported(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type Thing {
	id String primary
	a Mystery
	b Mystery
}`)

	wantCounts(t, res, map[diag.Code]int{
		diag.E_UNKNOWN_TYPE: 2,
	})
}

// The import resolves but does not declare the datatype, so alias resolution reports it and the primary-key
// check defers.
func TestLoad_PrimaryKeyTypedByResolvedImportMissingDatatype_SingleUnknownType(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as other
type Thing { id other.Missing primary }`),
		"other.yammm": []byte(`schema "other"
type Code = String[2,2]`),
	})

	wantCounts(t, res, map[diag.Code]int{
		diag.E_UNKNOWN_TYPE:             1,
		diag.E_INVALID_PRIMARY_KEY_TYPE: 0,
		diag.E_NO_PRIMARY_KEY:           0,
	})
}

func TestLoad_PrimaryKeyTypedByResolvedImportedDatatype_Resolves(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as other
type Thing { id other.Code primary }`),
		"other.yammm": []byte(`schema "other"
type Code = String[2,2]`),
	}, "main.yammm", schema.WithModuleRoot(t.TempDir()))
	if err != nil {
		t.Fatalf("a primary key typed by a resolved imported datatype must load cleanly: %v", err)
	}
	if s.IsZero() {
		t.Fatal("expected a non-zero schema")
	}
}

// The import resolved and lacks the member, so a reference that did not defer would be reported.
func TestLoad_TypeCollidingAlias_ReferencesDefer(t *testing.T) {
	t.Parallel()
	rows := map[string]string{
		"extends":  "type T extends T.Nope { id String primary }",
		"property": "type T { id String primary\n x T.Nope\n}",
		"relation": "type T { id String primary\n --> R (one) T.Nope\n}",
	}
	for name, body := range rows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{
				"main.yammm": []byte("schema \"m\"\nimport \"./a\" as T\n" + body + "\n"),
				"a.yammm":    []byte("schema \"a\"\ntype A { id String primary }\n"),
			})
			wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_ALIAS_COLLISION: 1})
		})
	}
}

// The refused import binds the empty alias, and an unqualified reference must not defer to it.
func TestLoad_UnnamedRefusedImport_LeavesLocalReferencesJudged(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte("schema \"m\"\nimport \"\xff\"\ntype T extends Nope { id String primary\n --> R (one) Nope2\n}\n"),
	})
	wantCounts(t, res, map[diag.Code]int{diag.E_SYNTAX: 1, diag.E_UNKNOWN_TYPE: 2})
}

func TestLoad_InheritCycle_ThroughARepeatedSupertypeIsOneIssue(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		"schema \"m\"\ntype A extends A, A { id String primary }\n",
		"schema \"m\"\ntype A extends B { id String primary }\ntype B extends A, A { id String primary }\n",
		"schema \"m\"\ntype B extends A { id String primary }\ntype A extends B, B { id String primary }\n",
	} {
		wantCounts(t, loadStringErr(t, source), map[diag.Code]int{diag.E_INHERIT_CYCLE: 1})
	}
}

// Every reader of the clause sees one edge.
func TestLoad_RepeatedSupertypeIsOneEdge(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, "schema \"m\"\ntype A extends Nope, Nope { id String primary }\n")
	wantCounts(t, res, map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1})

	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), "schema \"m\"\ntype B { id String primary }\ntype A extends B, B { }\n", "m.yammm", schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("load: %s", res)
	}
	a, ok := s.Type("A")
	if !ok {
		t.Fatal("no type A")
	}
	if n := len(slices.Collect(a.Inherits())); n != 1 {
		t.Errorf("Inherits holds %d references, want 1", n)
	}
}

// The cycle's message and span must not depend on map order.
func TestLoad_InheritCycle_ReportedFromTheFirstDeclaration(t *testing.T) {
	t.Parallel()
	const source = "schema \"m\"\ntype W extends U { id String primary }\ntype U extends W { id String primary }\n"
	for range 64 {
		res := loadStringErr(t, source)
		wantCounts(t, res, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1})
		for issue := range res.Issues() {
			if want := "inheritance cycle detected: W -> U -> W"; issue.Message() != want {
				t.Fatalf("message = %q, want %q", issue.Message(), want)
			}
			if line := issue.Span().Start.Line; line != 2 {
				t.Fatalf("span starts at line %d, want W's declaration on line 2", line)
			}
		}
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
		if !errors.Is(err, diag.E_CONTEXT_CANCELLED) {
			t.Fatalf("check %d: %v, want a cancellation", n+1, err)
		}
		res := diagtest.Failures(t, err)
		counts := res.SeverityCounts()
		if counts.Errors == 0 {
			continue
		}
		afterFailures++
		kept := min(counts.Errors, 100)
		if counts.Errors > 100 {
			pastLimit++
		}
		if counts.Fatal != 1 || res.Len() != kept+1 || res.DroppedCount() != counts.Errors-kept {
			t.Errorf("check %d: %d stored, %d dropped, counts %+v; want %d stored, the Fatal past %d Errors, and %d dropped", n+1, res.Len(), res.DroppedCount(), counts, kept+1, kept, counts.Errors-kept)
		}
		stored := false
		for issue := range res.Issues() {
			stored = stored || issue.Code() == diag.E_CONTEXT_CANCELLED
		}
		if !stored {
			t.Errorf("check %d: the cancellation was not kept among %d stored failures", n+1, res.Len())
		}
	}
	if afterFailures == 0 || pastLimit == 0 {
		t.Fatalf("%d cancellations came after a failure and %d past the limit: the fixture is vacuous", afterFailures, pastLimit)
	}
}
