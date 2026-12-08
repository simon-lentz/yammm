package schema_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// TestAnnotation_Validation_Errors is the table of per-rule rejection cases.
// Each schema is otherwise valid, so wantCounts pins the exact annotation
// diagnostic with no incidental extras.
func TestAnnotation_Validation_Errors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		source string
		want   map[diag.Code]int
	}{
		{
			name: "unknown property annotation",
			source: `schema "main"
type T {
	id String primary
	x String @nope
}`,
			want: map[diag.Code]int{diag.E_UNKNOWN_ANNOTATION: 1},
		},
		{
			name: "unknown type annotation",
			source: `schema "main"
type T {
	id String primary
	@@nope(id)
}`,
			want: map[diag.Code]int{diag.E_UNKNOWN_ANNOTATION: 1},
		},
		{
			name: "placement mismatch: writeOnce at type level",
			source: `schema "main"
type T {
	id String primary
	@@writeOnce
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "placement mismatch: vector at type level",
			source: `schema "main"
type T {
	id String primary
	@@vector(cosine)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@index takes no arguments",
			source: `schema "main"
type T {
	id String primary
	x String @index(id)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@index on non-scalar (Vector)",
			source: `schema "main"
type T {
	id String primary
	v Vector[4] @index
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@index on sole primary key",
			source: `schema "main"
type T {
	id String primary @index
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@index unknown property",
			source: `schema "main"
type T {
	id String primary
	@@index(ghost)
}`,
			want: map[diag.Code]int{diag.E_UNKNOWN_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@index duplicate reference",
			source: `schema "main"
type T {
	id String primary
	x String
	@@index(x, x)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@@index non-scalar member",
			source: `schema "main"
type T {
	id String primary
	v Vector[4]
	@@index(id, v)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@fulltext takes no arguments",
			source: `schema "main"
type T {
	id String primary
	x String @fulltext(id)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@fulltext on non-text scalar (Integer)",
			source: `schema "main"
type T {
	id String primary
	n Integer @fulltext
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			// The sharpest text-only boundary: UUID is range-indexable but is an
			// opaque identifier, not tokenized text.
			name: "@fulltext on UUID",
			source: `schema "main"
type T {
	id String primary
	u UUID @fulltext
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@fulltext on Vector",
			source: `schema "main"
type T {
	id String primary
	v Vector[4] @fulltext
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@fulltext with no arguments",
			source: `schema "main"
type T {
	id String primary
	x String
	@@fulltext
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@@fulltext unknown property",
			source: `schema "main"
type T {
	id String primary
	@@fulltext(ghost)
}`,
			want: map[diag.Code]int{diag.E_UNKNOWN_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@fulltext duplicate reference",
			source: `schema "main"
type T {
	id String primary
	x String
	@@fulltext(x, x)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@@fulltext non-text member (Date)",
			source: `schema "main"
type T {
	id String primary
	x String
	d Date
	@@fulltext(x, d)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@fulltext literal argument",
			source: `schema "main"
type T {
	id String primary
	x String
	@@fulltext("x")
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@vector wrong keyword",
			source: `schema "main"
type T {
	id String primary
	v Vector[4] @vector(hnsw)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@vector on a Vector over 4096 dimensions",
			source: `schema "main"
type T {
	id String primary
	v Vector[4097] @vector(cosine)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@vector on a datatype Vector over 4096 dimensions",
			source: `schema "main"
type Wide = Vector[65536]
type T {
	id String primary
	v Wide @vector(euclidean)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@vector on non-Vector",
			source: `schema "main"
type T {
	id String primary
	x String @vector(cosine)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@writeOnce on sole primary key",
			source: `schema "main"
type T {
	id String primary @writeOnce
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@writeOnce on composite primary-key member",
			source: `schema "main"
type T {
	a String primary @writeOnce
	b String primary
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "literal argument where reference required",
			source: `schema "main"
type T {
	id String primary
	x String
	@@index("x")
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "own-body exact-duplicate @@index",
			source: `schema "main"
type T {
	id String primary
	x String
	@@index(x)
	@@index(x)
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "duplicate property annotation name",
			source: `schema "main"
type T {
	id String primary
	x String @index @index
}`,
			want: map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "multiple independent annotation errors reported together",
			source: `schema "main"
type T {
	id String primary
	x String @nope
	y String @vector(cosine)
}`,
			want: map[diag.Code]int{diag.E_UNKNOWN_ANNOTATION: 1, diag.E_INVALID_ANNOTATION_TARGET: 1},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := loadStringErr(t, tc.source)
			wantCounts(t, res, tc.want)
		})
	}
}

func TestAnnotation_Validation_ValidKindsLoadClean(t *testing.T) {
	t.Parallel()
	loadOK(t, `schema "main"
type Document {
	content_hash String primary
	state String @index
	published_on Date @index
	embedding Vector[768] @vector(cosine)
	first_seen Timestamp @writeOnce
	@@index(state, published_on)
}`)
}

// Every text kind is fulltext-eligible, through an alias too, and @fulltext
// composes with @index on the same property (distinct annotation names).
func TestAnnotation_Fulltext_ValidKindsLoadClean(t *testing.T) {
	t.Parallel()
	loadOK(t, `schema "main"
type Email = Pattern["^[^@]+@[^@]+$"]
type Document {
	content_hash String primary
	title String required @fulltext
	body String @fulltext @index
	state Enum["draft", "published"] @fulltext
	contact Email @fulltext
	@@fulltext(title, body)
}`)
}

// Primary keys are fulltext-eligible for both placements, sole or composite:
// the uniqueness constraint's backing index is a range index and cannot serve
// fulltext queries, so no redundancy rule applies — the deliberate contrast
// with @index over a sole key.
func TestAnnotation_Fulltext_PrimaryKeyAllowed(t *testing.T) {
	t.Parallel()
	loadOK(t, `schema "main"
type Sole {
	id String primary @fulltext
	@@fulltext(id)
}
type Composite {
	a String primary @fulltext
	b String primary
}`)
}

func TestAnnotation_Fulltext_InheritedPropertyRefResolves(t *testing.T) {
	t.Parallel()
	loadOK(t, `schema "main"
abstract type Base {
	id String primary
	title String
}
type Derived extends Base {
	summary String
	@@fulltext(title, summary)
}`)
}

// An unresolved supertype defers the unknown-reference report: the property may
// live on an ancestor the failed reference hides.
func TestAnnotation_Fulltext_DeferredSupertype_UnknownRefSilent(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadString(t.Context(), `schema "main"

type Entity extends ext.Base {
	id String primary
	@@fulltext(ghost)
}
`, "main.yammm")
	if errors.Is(err, diag.E_UNKNOWN_ANNOTATION_TARGET) {
		t.Errorf("@@fulltext under an unresolved supertype must defer the unknown-reference report, got: %v", err)
	}
}

// @@fulltext arguments are stamped as property references on success.
func TestAnnotation_Fulltext_StampsArgKinds(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
type T {
	id String primary
	title String
	@@fulltext(id, title)
}`)
	ty := schemaType(t, s, "T")
	all := slices.Collect(ty.AllAnnotations())
	if len(all) == 0 {
		t.Fatal("T should carry the @@fulltext annotation")
	}
	for i, arg := range all[0].Args() {
		if arg.Kind() != schema.ArgPropertyRef {
			t.Errorf("@@fulltext arg %d kind: got %v, want ArgPropertyRef", i, arg.Kind())
		}
	}
}

// @fulltext's arity error names the @@fulltext multi-property form, matching
// the @index arity hint's shape.
func TestAnnotation_Fulltext_ArityHintsTypeLevel(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type T {
	id String primary
	x String @fulltext(id)
}`)
	for issue := range res.Issues() {
		if issue.Code() == diag.E_INVALID_ANNOTATION {
			if !strings.Contains(issue.Message(), "@@fulltext") {
				t.Errorf("arity message should hint the @@fulltext form, got: %q", issue.Message())
			}
			return
		}
	}
	t.Fatalf("expected an E_INVALID_ANNOTATION issue, got: %v", res)
}

func TestAnnotation_Validation_CompositePKMemberIndexAllowed(t *testing.T) {
	t.Parallel()
	// A member of a composite primary key is legitimately indexable — the
	// composite backing index does not serve single-property lookups on it.
	loadOK(t, `schema "main"
type T {
	a String primary @index
	b String primary
}`)
}

func TestAnnotation_Validation_InheritedPropertyRefResolves(t *testing.T) {
	t.Parallel()
	// @@index may name an inherited property; validation runs post-linearization.
	loadOK(t, `schema "main"
abstract type Base {
	id String primary
	state String
}
type Derived extends Base {
	published_on Date
	@@index(state, published_on)
}`)
}

func TestAnnotation_Validation_PartTypeAnnotations(t *testing.T) {
	t.Parallel()
	// A part type's index annotations validate exactly like a concrete
	// type's; @writeOnce is rejected on ANY part property, because a part is
	// replaced whole on every parent write and create-once semantics cannot
	// hold there.
	loadOK(t, `schema "main"
part type Wheel {
	serial String primary
	size Integer @index
}`)

	res := loadStringErr(t, `schema "main"
part type Wheel {
	serial String primary
	size Integer
	first_seen Timestamp @writeOnce
}`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})

	// On a part's declared primary the part rejection wins; still one issue.
	res = loadStringErr(t, `schema "main"
part type Wheel {
	serial String primary @writeOnce
	size Integer
}`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})
}

func TestAnnotation_Validation_StampsArgKinds(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
type T {
	id String primary
	state String
	embedding Vector[768] @vector(cosine)
	@@index(id, state)
}`)
	ty := schemaType(t, s, "T")
	// @vector keyword arg
	v, ok := typeProperty(t, ty, "embedding").Annotation("vector")
	if !ok {
		t.Fatal("embedding should carry @vector")
	}
	if args := v.Args(); len(args) != 1 {
		t.Fatalf("@vector should have exactly one arg, got %d", len(args))
	} else if args[0].Kind() != schema.ArgKeyword {
		t.Errorf("@vector arg kind: got %v, want ArgKeyword", args[0].Kind())
	}
	// @@index property-ref args
	all := slices.Collect(ty.AllAnnotations())
	if len(all) == 0 {
		t.Fatal("T should carry the @@index annotation")
	}
	idx := all[0]
	for i, arg := range idx.Args() {
		if arg.Kind() != schema.ArgPropertyRef {
			t.Errorf("@@index arg %d kind: got %v, want ArgPropertyRef", i, arg.Kind())
		}
	}
}

func TestAnnotation_Validation_IndexArityHintsComposite(t *testing.T) {
	t.Parallel()
	// @index takes no arguments; the arity error names the @@index composite form
	// so a "single @ meant as type-level" mistake gets an actionable hint.
	res := loadStringErr(t, `schema "main"
type T {
	id String primary
	x String @index(id)
}`)
	for issue := range res.Issues() {
		if issue.Code() == diag.E_INVALID_ANNOTATION {
			if !strings.Contains(issue.Message(), "@@index") {
				t.Errorf("arity message should hint the @@index composite form, got: %q", issue.Message())
			}
			return
		}
	}
	t.Fatalf("expected an E_INVALID_ANNOTATION issue, got: %v", res)
}

// A Vector whose dimension the parser refused keeps its kind, so every
// annotation-target rule judges it as it judges a Vector of a legal dimension,
// beside the constraint error that refused the dimension.
func TestAnnotation_Validation_ARefusedVectorDimensionIsJudgedAsAVector(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
	}{
		{"vector", "\te Vector[%s] @vector(cosine)"},
		{"index", "\te Vector[%s] @index"},
		{"compositeIndex", "\te Vector[%s]\n\t@@index(e)"},
		{"fulltext", "\te Vector[%s] @fulltext"},
		{"compositeFulltext", "\te Vector[%s]\n\t@@fulltext(e)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			load := func(dims string) map[diag.Code]int {
				src := "schema \"main\"\ntype T {\n\tid String primary\n" + fmt.Sprintf(tt.body, dims) + "\n}"
				_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.LoadString(t.Context(), src, "main.yammm", schema.WithWarnings(warn))
				})
				return codeCounts(res)
			}
			refused, legal := load("0"), load("3")
			if refused[diag.E_INVALID_CONSTRAINT] != 1 {
				t.Fatalf("the refused dimension draws %d constraint error(s), want 1", refused[diag.E_INVALID_CONSTRAINT])
			}
			if got, want := refused[diag.E_INVALID_ANNOTATION_TARGET], legal[diag.E_INVALID_ANNOTATION_TARGET]; got != want {
				t.Errorf("annotation-target errors: Vector[0] draws %d, Vector[3] draws %d", got, want)
			}
		})
	}
}

// The three @vector argument diagnostics are distinct: a quoted keyword suggests
// un-quoting, a quoted non-keyword says "not a literal" without misleading
// advice, and a bare unknown keyword names the valid set. This pins that they
// actually differ rather than collapsing to one generic arity message.
func TestAnnotation_Vector_ArgumentDiagnostics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, arg, wantSubstr string
	}{
		{"quoted keyword", `"cosine"`, "not a quoted string"},
		{"quoted non-keyword", `"bogus"`, "not a literal"},
		{"bare unknown", "sigmoid", "unknown @vector similarity"},
		{"numeric literal", "3", "not a literal"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := loadStringErr(t, `schema "main"
type T {
	id String primary
	emb Vector[8] @vector(`+tc.arg+`)
}`)
			var msg string
			for i := range res.Issues() {
				if i.Code() == diag.E_INVALID_ANNOTATION {
					msg = i.Message()
					break
				}
			}
			if !strings.Contains(msg, tc.wantSubstr) {
				t.Errorf("@vector(%s): message %q should contain %q", tc.arg, msg, tc.wantSubstr)
			}
		})
	}
}

// annotationDisplay echoes a duplicated type-level annotation in its SOURCE
// spelling: a string literal is re-quoted, a bare literal is not, and a
// zero-argument annotation shows no parentheses (which the grammar would reject).
func TestAnnotation_DuplicateDisplay_FaithfulSpelling(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, body, wantSubstr string
	}{
		// @@index arguments are property refs (identifiers), echoed bare.
		{"identifier args", "id String primary\n\ta String\n\t@@index(a)\n\t@@index(a)", "@@index(a)"},
		// A string-literal arg (invalid, but duplicated) must be RE-QUOTED in the
		// echo — its stored text is unquoted.
		{"string literal arg", "id String primary\n\t@@index(\"a\")\n\t@@index(\"a\")", `@@index("a")`},
		// A bare literal (number) must be shown as its own spelling, NOT re-quoted.
		{"bare literal arg", "id String primary\n\t@@index(3)\n\t@@index(3)", "@@index(3)"},
		// The lexer accepts either delimiter, so a single-quoted argument must be
		// echoed with the quotes the source actually used, not normalised to
		// double quotes by re-quoting through strconv.
		{"single-quoted arg", "id String primary\n\t@@index('a')\n\t@@index('a')", "@@index('a')"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := loadStringErr(t, "schema \"main\"\ntype T {\n\t"+tc.body+"\n}")
			var msg string
			for i := range res.Issues() {
				if i.Code() == diag.E_INVALID_ANNOTATION && strings.Contains(i.Message(), "more than once") {
					msg = i.Message()
					break
				}
			}
			if !strings.Contains(msg, tc.wantSubstr) {
				t.Errorf("duplicate message %q should echo %q", msg, tc.wantSubstr)
			}
			if strings.Contains(msg, "()") {
				t.Errorf("duplicate message must not render an empty argument list: %q", msg)
			}
		})
	}
}

// A duplicated zero-argument annotation renders without parentheses.
func TestAnnotation_DuplicateDisplay_ZeroArgNoParens(t *testing.T) {
	t.Parallel()
	// @@writeOnce is misplaced (a property-level name at type level) AND
	// duplicated; the duplicate message must read "@@writeOnce", never
	// "@@writeOnce()".
	res := loadStringErr(t, `schema "main"
type T {
	id String primary
	@@writeOnce
	@@writeOnce
}`)
	for i := range res.Issues() {
		if strings.Contains(i.Message(), "more than once") && strings.Contains(i.Message(), "()") {
			t.Errorf("zero-arg duplicate must not show (): %q", i.Message())
		}
	}
}

// A yammm string literal can carry an escape the lexer accepts but Go's unquoter
// rejects (\u with no hex digits). Such an argument must not be labelled
// tokenString — its text is not actually unquoted — or two distinct source
// literals collide in identity() (a false duplicate that also swallows the
// second's own error) and displayText re-quotes the already-quoted raw.
func TestAnnotation_UnunquotableStringArgs_NotConflated(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type T {
	id String primary
	@@index("\u")
	@@index("\"\\u\"")
}`)
	// Two DISTINCT literal-arg errors, and no spurious "declares ... more than once".
	if n := codeCounts(res)[diag.E_INVALID_ANNOTATION]; n != 2 {
		t.Errorf("two distinct bad string args should each err; got %d: %v", n, res)
	}
	for i := range res.Issues() {
		if strings.Contains(i.Message(), "more than once") {
			t.Errorf("distinct source literals must not be reported as duplicates: %s", i.Message())
		}
	}
}

// A property annotation that begins a line binds to the property ABOVE
// it, because the grammar's property-trailing annotation* ignores line breaks.
// A reader coming from a prefix-decorator language means the property BELOW,
// and nothing else in the load tells the two readings apart — the schema was
// accepted and the wrong property carried the marker into the emitted DDL.
func TestAnnotation_DetachedFromProperty_IsRejected(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type Doc {
	id String primary
	state String
	@index
	published_on Date
}`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1})
	var msg string
	for i := range res.Issues() {
		msg = i.Message()
	}
	// The message must name the property it actually attached to, so the user
	// can see which reading the loader took.
	for _, want := range []string{
		"@index", "stands on a line below", `"state"`, "@@index",
		"write it after that property on the line where the property ends",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message should mention %q; got %q", want, msg)
		}
	}
}

// A detached annotation is advised to take its type-level form only when the
// loader accepts one: it refuses @@vector and @@writeOnce. A name the property
// placement does not accept draws the refusal it draws after the property.
func TestAnnotation_DetachedFromProperty_AdvisesOnlyAnAcceptedForm(t *testing.T) {
	t.Parallel()
	const detached = `stands on a line below property "a" declared on line 4, but attaches to it; ` +
		"write it after that property on the line where the property ends"
	for _, c := range []struct {
		line string
		code diag.Code
		want string
	}{
		{"\t@index", diag.E_INVALID_ANNOTATION, "annotation @index " + detached + ", or use @@index for a type-level annotation"},
		{"\t@vector(cosine)", diag.E_INVALID_ANNOTATION, "annotation @vector " + detached},
		{"\t@writeOnce", diag.E_INVALID_ANNOTATION, "annotation @writeOnce " + detached},
		{"\t@nope", diag.E_UNKNOWN_ANNOTATION, "unknown annotation @nope"},
	} {
		res := loadStringErr(t, "schema \"main\"\ntype Doc {\n\tid String primary\n\ta Vector[3]\n"+c.line+"\n\tb String\n}")
		var got []string
		for i := range res.Issues() {
			got = append(got, i.Code().String()+" "+i.Message())
		}
		if want := []string{c.code.String() + " " + c.want}; !slices.Equal(got, want) {
			t.Errorf("%s: issues %q, want %q", c.line, got, want)
		}
	}
}

// Each annotation on a line that begins with one is refused: none follows the
// property's last token, whatever the line's first name is.
func TestAnnotation_DetachedFromProperty_RefusesTheWholeLine(t *testing.T) {
	t.Parallel()
	const detached = `stands on a line below property "a" declared on line 4, but attaches to it; ` +
		"write it after that property on the line where the property ends"
	for _, c := range []struct {
		line string
		want []string
	}{
		{"\t@nope @index", []string{
			"E_UNKNOWN_ANNOTATION unknown annotation @nope",
			"E_INVALID_ANNOTATION annotation @index " + detached + ", or use @@index for a type-level annotation",
		}},
		{"\t@index @writeOnce", []string{
			"E_INVALID_ANNOTATION annotation @index " + detached + ", or use @@index for a type-level annotation",
			"E_INVALID_ANNOTATION annotation @writeOnce " + detached,
		}},
	} {
		res := loadStringErr(t, "schema \"main\"\ntype Doc {\n\tid String primary\n\ta String\n"+c.line+"\n\tb String\n}")
		var got []string
		for i := range res.Issues() {
			got = append(got, i.Code().String()+" "+i.Message())
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: issues %q, want %q", c.line, got, c.want)
		}
	}
}

// An annotation after one whose arguments span lines does not begin a line, so
// it stays attached where it is written.
func TestAnnotation_AfterArgumentsThatSpanLinesIsAttached(t *testing.T) {
	t.Parallel()
	src := "schema \"main\"\ntype Doc {\n\tid String primary\n\tv Vector[3] @vector(\n\t\tcosine) @writeOnce\n}"
	if _, res := loadNoErr(t, src); res.Len() != 0 {
		t.Errorf("got %v, want a clean load", res)
	}
}

// A Vector of 4096 dimensions takes @vector, and one over it loads unannotated.
func TestAnnotation_Vector_TakesUpTo4096Dimensions(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"id String primary\n\tv Vector[4096] @vector(cosine)",
		"id String primary\n\tv Vector[65536]",
	} {
		if _, res := loadNoErr(t, "schema \"main\"\ntype Doc {\n\t"+body+"\n}"); res.Len() != 0 {
			t.Errorf("%s: got %v, want a clean load", body, res)
		}
	}
}

// A @vector over more than 4096 dimensions is refused at its property, written
// or through a datatype.
func TestAnnotation_Vector_OverTheBoundIsRefusedAtItsProperty(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"schema \"main\"\ntype Doc {\n\tid String primary\n\tv Vector[4097] @vector(cosine)\n}",
		"schema \"main\"\ntype Wide = Vector[5000]\ntype Doc {\n\tid String primary\n\tv Wide @vector(cosine)\n}",
	} {
		res := loadStringErr(t, src)
		wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})
		for is := range res.Issues() {
			if at := src[is.Span().Start.Offset:]; !strings.HasPrefix(at, "v ") {
				t.Errorf("%q: the refusal stands at %q, want the property", src, at)
			}
		}
	}
}

// The same-line forms stay valid — the rule must not cost the ordinary syntax.
func TestAnnotation_SameLine_StaysValid(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"id String primary\n\tpublished_on Date @index",
		"id String primary\n\tfirst_seen Timestamp @writeOnce @index",
		"id String primary\n\tstate Enum[\n\t\t\"a\",\n\t\t\"b\",\n\t] @index",
	} {
		if _, res := loadNoErr(t, "schema \"main\"\ntype Doc {\n\t"+body+"\n}"); res.Len() != 0 {
			t.Errorf("same-line annotations must load clean, got: %v", res)
		}
	}
}
