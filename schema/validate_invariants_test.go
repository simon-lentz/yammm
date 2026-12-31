package schema_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// orderSchema ends with Order, so an invariant goes before its last brace. Alt and Other hold each shared
// member at kinds that agree, and StringTagged and NumberTagged declare tag at disjoint kinds.
var orderSchema = testdataSchema("order")

// invariantIssues loads [orderSchema] with inv as Order's invariant, and returns each issue as its code and
// the message before " in invariant".
func invariantIssues(t *testing.T, inv string) []string {
	t.Helper()
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), strings.TrimSuffix(orderSchema, "}\n")+"\t! \"m\" "+inv+"\n}\n", "s.yammm", schema.WithWarnings(warn))
	})
	var got []string
	for is := range res.Issues() {
		msg, _, _ := strings.Cut(is.Message(), " in invariant")
		got = append(got, is.Code().String()+" "+msg)
	}
	return got
}

// wantIssues checks the issues each invariant of rows draws.
func wantIssues(t *testing.T, rows map[string][]string) {
	t.Helper()
	for inv, want := range rows {
		t.Run(inv, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, want, invariantIssues(t, inv))
		})
	}
}

// wantIssue checks that each invariant draws the one issue want.
func wantIssue(t *testing.T, want string, invs ...string) {
	t.Helper()
	for _, inv := range invs {
		t.Run(inv, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, []string{want}, invariantIssues(t, inv))
		})
	}
}

func wantLoads(t *testing.T, invs ...string) {
	t.Helper()
	for _, inv := range invs {
		t.Run(inv, func(t *testing.T) {
			t.Parallel()
			assert.Empty(t, invariantIssues(t, inv))
		})
	}
}

// receiverIssue is the issue of a function whose receiver is not what it takes.
func receiverIssue(function, what string) string {
	return "E_INVALID_INVARIANT " + function + " takes " + what + ", and its receiver is not one"
}

func TestLoad_AnInvariantIssueNamesItsInvariantAndType(t *testing.T) {
	t.Parallel()
	res := issuesOf(t, `type T {
	id String primary
	! "twice" nope == 1 || nope == 2
	! "again" nope == 1
	! "call" id -> p
	! "fine" id != ""
}
`)
	assert.Equal(t, []string{
		`E_UNKNOWN_PROPERTY@4:2 unknown property "nope" in invariant "twice" on type "T"`,
		`E_UNKNOWN_PROPERTY@5:2 unknown property "nope" in invariant "again" on type "T"`,
		`E_INVALID_INVARIANT@6:2 unknown function "p" in invariant "call" on type "T"`,
	}, issueLines(res))
}

func TestLoad_AnInvariantIsJudgedOnTheTypeThatDeclaresIt(t *testing.T) {
	t.Parallel()
	res := issuesOf(t, `abstract type Base {
	id String primary
	! "m" nope > 0
}
type A extends Base {}
type B extends Base {}
`)
	assert.Equal(t, []string{`E_UNKNOWN_PROPERTY@4:2 unknown property "nope" in invariant "m" on type "Base"`}, issueLines(res))
}

// The target's fault has its own issue, so an invariant that reads the association draws none.
func TestLoad_AnAssociationWithNoKnownKeyMakesNoClaim(t *testing.T) {
	t.Parallel()
	for target, want := range map[string][]string{
		"Gone":    {`E_UNKNOWN_TYPE@7:14 type "Gone" referenced in association "R" does not exist`},
		"Keyless": {`E_INVALID_ASSOCIATION_TARGET@7:2 association "R" in type "T" cannot target abstract type "Keyless" (associations must reference a concrete type)`},
	} {
		res := issuesOf(t, "abstract type Keyless {\n\tn String\n}\ntype T {\n\tid String primary\n\t--> R (one) "+target+"\n\t! \"m\" (R -> Upper) != (R -> Abs)\n}\n")
		assert.Equal(t, want, issueLines(res))
	}
}

func TestStaticInvariant_AnUnknownNameIsRefused(t *testing.T) {
	t.Parallel()
	wantIssue(t, `E_UNKNOWN_PROPERTY unknown property "nope"`, `nope != ""`, `nope > 0 && nope < 9`, `name -> TrimPrefix(nope) != ""`, `nope ? { true : false }`)
	wantIssue(t, `E_UNKNOWN_PROPERTY unknown property "nope" on type "Order"`, `$self.nope != ""`)
	wantIssue(t, `E_UNKNOWN_PROPERTY unknown property "nope" on type "Line"`,
		`LINES -> All |$l| { $l.nope > 0 }`,
		`LINES -> All { $0.nope > 0 }`,
		`LINES[0].nope > 0`,
		`LINES -> First.nope > 0`,
		`MAIN_LINE.nope > 0`,
		`(f1 ? { MAIN_LINE : LINES[0] }).nope > 0`,
		`LINES -> All |$l| { $l.nope -> Len > 0 }`,
		`(LINES -> Reduce(0) |$acc, $l| { $acc + $l.nope }) > 0`,
	)
	// a function is no member
	wantIssue(t, `E_UNKNOWN_PROPERTY unknown property "Len" on type "Line"`, `LINES -> All |$l| { $l.Len > 0 }`)
	wantIssue(t, `E_UNKNOWN_PROPERTY unknown property "qty" on type "Item"`, `LINES -> Map |$l| { $l.ITEM } -> All |$x| { $x.qty > 0 }`)
	// a name is read in the case it is declared in
	wantIssue(t, `E_UNKNOWN_PROPERTY unknown property "Name"`, `Name != ""`)
	wantIssue(t, `E_UNKNOWN_PROPERTY unknown property "QTY" on type "Line"`, `MAIN_LINE.QTY > 0`)
	wantIssue(t, "E_INVALID_INVARIANT undefined variable $Name", `$Name != ""`)
	wantIssue(t, "E_INVALID_INVARIANT undefined variable $myvar", `tags -> All |$myVar| { $myvar -> Len > 0 }`)
	wantIssue(t, "E_INVALID_INVARIANT undefined variable $nope", `$nope > 0`)
}

func TestStaticInvariant_AnUnknownFunctionIsRefused(t *testing.T) {
	t.Parallel()
	// the operands of the call are still judged
	wantIssues(t, map[string][]string{
		`name -> Slice(nope, 2) != ""`: {`E_INVALID_INVARIANT unknown function "Slice"`, `E_UNKNOWN_PROPERTY unknown property "nope"`},
	})
	// a property access has the name p in the parsed tree, and an operator the name in
	wantIssue(t, `E_INVALID_INVARIANT unknown function "p"`,
		`id -> p`, `$self -> p`, `self -> p`, `1 -> p`, `"nope" -> p`, `"id" -> p`, `"name" -> p > 1`, `id -> p()`, `tags -> p |$x| { $x }`,
	)
	wantIssue(t, `E_INVALID_INVARIANT unknown function "Bogus"`, `LINES -> Bogus |$l| { $l.qty > 0 }`)
	wantIssue(t, `E_INVALID_INVARIANT unknown function "in"`, `"a" -> in(tags)`)
}

func TestStaticInvariant_AMemberIsReadThroughWhatHoldsIt(t *testing.T) {
	t.Parallel()
	wantLoads(t,
		`LINES -> All |$l| { $l.qty > 0 }`,
		`LINES -> All { $0.qty > 0 }`,
		`LINES[0].qty > 0`,
		`MAIN_LINE.qty > 0`,
		`LINES -> First.qty > 0`,
		`LINES -> Filter |$l| { $l.qty > 0 } -> All |$l| { $l.id != "" }`,
		`LINES -> Map |$l| { $l.ITEM } -> All |$x| { $x.sku != "" }`,
		`LINES -> Reduce(0) |$acc, $l| { $acc + $l.qty } > 0`,
		`LINES -> All |$l| { $l.tags[0] != "" }`,
		`LINES -> All |$l| { $l.ITEM.sku != "" }`,
		`self.name -> Len > 0`,
		`$self.name -> Len > 0`,
		`$self.tags[0] != ""`,
		`$LINES -> Len > 0`,
		`$name != ""`,
	)
	wantIssue(t, `E_INVALID_INVARIANT "length" is read from a value that has no members`, `name.length > 0`)
	wantIssue(t, `E_INVALID_INVARIANT "qty" is read from a list`, `LINES.qty > 0`)
}

func TestStaticInvariant_ANameInALambdaIsAParameterBeforeItIsAMember(t *testing.T) {
	t.Parallel()
	wantLoads(t,
		`LINES -> All |$name| { name.qty > 0 }`,
		`LINES -> All |$self| { $self.qty > 0 }`,
		`LINES -> All |$L| { $L.qty > 0 }`,
		`LINES -> All |$l| { l != nil }`,
		`(note -> Lest { name }) != ""`,
	)
}

func TestStaticInvariant_AnAssociationIsReadAsItsTargetsKey(t *testing.T) {
	t.Parallel()
	wantLoads(t,
		`PLACED_BY == "c1"`,
		`PLACED_BY + "!" == "c1!"`,
		`(PLACED_BY -> Default("c1")) == "c1"`,
		`CUSTOMERS -> Len > 0`,
		`CUSTOMERS -> All |$c| { $c -> Upper != "" }`,
		`REGION -> Len == 2`,
		`REGION[0] -> Upper != ""`,
		`REGION -> Default(["a", "b"]) -> Len == 2`,
	)
	wantIssue(t, `E_INVALID_INVARIANT "name" is read through an association`,
		`PLACED_BY.name != ""`, `CUSTOMERS -> First.name != ""`, `CUSTOMERS -> All |$c| { $c.name != "" }`, `REGION.name != ""`, `(f1 ? { REGION : REGION }).name != ""`, `(REGION + REGION)[0].name != ""`,
	)
	// a concatenation is a list of its own
	wantIssue(t, `E_INVALID_INVARIANT "name" is read from a list`, `(REGION + REGION).name != ""`)
	wantIssue(t, receiverIssue("Upper", "a string"), `REGION -> Upper != ""`)
	wantIssue(t, receiverIssue("Sort", "a list"), `PLACED_BY -> Sort -> Len > 0`)
	wantIssue(t, "E_INVALID_INVARIANT Default takes a fallback of its receiver's kind", `PLACED_BY -> Default(0) -> Abs > 0`)
}

// A read after the miscased relation is not judged, and a second read of it in one invariant is the same
// mistake.
func TestStaticInvariant_ARelationIsReadByItsDeclaredName(t *testing.T) {
	t.Parallel()
	wantLoads(t,
		`PLACED_BY != nil`, `$PLACED_BY != nil`, `MAIN_LINE.ITEM != nil`, `$MAIN_LINE.ITEM != nil`, `LINES -> All |$l| { $l.ITEM != nil }`,
	)
	wantIssue(t, `E_INVALID_NAME relation PLACED_BY on type "Order" is read as "placed_by"`, `placed_by != nil`, `$placed_by != nil`)
	wantIssue(t, `E_INVALID_NAME relation PLACED_BY on type "Order" is read as "pLACED_BY"`, `pLACED_BY != nil`)
	wantIssue(t, `E_INVALID_NAME relation PLACED_BY on type "Order" is read as "Placed_By"`, `Placed_By != nil && Placed_By != nil`)
	wantIssue(t, `E_INVALID_NAME relation MAIN_LINE on type "Order" is read as "Main_Line"`, `Main_Line.nope != nil`, `$Main_Line.ITEM != nil`)
	wantIssue(t, `E_INVALID_NAME relation ITEM on type "Line" is read as "Item"`, `MAIN_LINE.Item.nope != nil`, `LINES -> All |$l| { $l.Item != nil }`)
}

func TestLoad_ARelationNameIsNoPropertyInAnotherCase(t *testing.T) {
	t.Parallel()
	const (
		collision = "E_PROPERTY_RELATION_COLLISION"
		types     = `type C {
	id String primary
}
type T {
	id String primary
	--> WORKS_AT (_) C
`
	)
	for members, want := range map[string][]string{
		"\twORKS_AT String\n\t! \"bare\" wORKS_AT != \"\"\n\t! \"variable\" $wORKS_AT != \"\"\n": {collision},
		"\tworks_at String\n\t! \"m\" Works_At != nil\n":                                         {"E_INVALID_NAME", collision},
	} {
		var got []string
		for is := range issuesOf(t, types+members+"}\n").Issues() {
			got = append(got, is.Code().String())
		}
		assert.ElementsMatch(t, want, got, members)
	}
}

// Both orders of the alternatives are judged.
func TestLoad_ARelationSpellingIsJudgedOnEveryTypeAValueMayBe(t *testing.T) {
	t.Parallel()
	for _, alternatives := range []string{"P : R", "R : P"} {
		res := issuesOf(t, `part type Leaf {
	id String primary
}
part type WithProperty {
	id String primary
	item String
}
part type WithRelation {
	id String primary
	*-> ITEM (one) Leaf
}
type Owner {
	id String primary
	f Boolean
	*-> P (one) WithProperty
	*-> R (one) WithRelation
	! "m" (f ? { `+alternatives+` }).item != nil
}
`)
		assert.Equal(t, []string{
			`E_INVALID_NAME@18:2 relation ITEM on type "WithRelation" is read as "item" in invariant "m" on type "Owner": a relation is read by its declared name ITEM`,
		}, issueLines(res), alternatives)
	}
}

func TestLoad_AMemberOfAnImportedTypeIsJudgedByItsOwnSchema(t *testing.T) {
	t.Parallel()
	const lib = `abstract type Ancestor {
	note String
}
part type Mid extends Ancestor {
	id String primary
}
`
	main := func(member string) string {
		return "import \"./lib\"\ntype T {\n\tid String primary\n\t*-> PART (one) lib.Mid\n\t! \"m\" PART." + member + " != nil\n}\n"
	}
	_, res := loadWithLib(t, main("note"), lib)
	assert.Empty(t, issueLines(res))
	_, res = loadWithLib(t, main("nope"), lib)
	assert.Equal(t, []string{`E_UNKNOWN_PROPERTY@6:2 unknown property "nope" on type "lib.Mid" in invariant "m" on type "T"`}, issueLines(res))
}

// Main declares a type with the target's name.
func TestLoad_AnInheritedRelationKeepsTheTargetItsDeclarerNamed(t *testing.T) {
	t.Parallel()
	const lib = `part type LineItem {
	id String primary
	name String
}
abstract type HasLines {
	id String primary
	*-> LINES (one:many) LineItem
}
`
	main := func(member string) string {
		return "import \"./lib\"\npart type LineItem {\n\tid String primary\n\tlabel String\n}\n" +
			"type Order extends lib.HasLines {\n\t! \"m\" LINES -> All |$l| { $l." + member + " != \"\" }\n}\n"
	}
	_, res := loadWithLib(t, main("name"), lib)
	assert.Empty(t, issueLines(res))
	_, res = loadWithLib(t, main("label"), lib)
	assert.Equal(t, []string{`E_UNKNOWN_PROPERTY@8:2 unknown property "label" on type "lib.LineItem" in invariant "m" on type "Order"`}, issueLines(res))
}

func TestStaticInvariant_AnInvariantIsABoolean(t *testing.T) {
	t.Parallel()
	for value, what := range map[string]string{
		`tags`:                             "a list",
		`MAIN_LINE`:                        "an instance",
		`$self`:                            "an instance",
		`name`:                             "a string",
		`MAIN_LINE.qty`:                    "a number",
		`1.5`:                              "a number",
		`(note -> Then |$n| { $n + "!" })`: "a string",
	} {
		wantIssue(t, `E_INVALID_INVARIANT invariant "m" on type "Order" evaluates to `+what+", and an invariant evaluates to a boolean", value)
	}
	// nil is read as false, and a value of no known kind may be a boolean
	wantLoads(t, `f1`, `nil`, `f1 ? { name : true }`, `f1 ? { tags : true }`, `tags -> Reduce(true) |$a, $x| { $a }`)
}

func TestStaticInvariant_AReceiverIsWhatTheFunctionTakes(t *testing.T) {
	t.Parallel()
	for function, row := range map[string]struct {
		what string
		invs []string
	}{
		"Upper":   {"a string", []string{`tags -> Upper == "A"`, `MAIN_LINE -> Upper != ""`, `MAIN_LINE.qty -> Upper != ""`}},
		"Abs":     {"a number", []string{`name -> Abs > 0`, `f1 -> Abs > 0`, `MAIN_LINE -> Abs > 0`, `tags -> Abs > 0`}},
		"Len":     {"a string, a list or a map", []string{`f1 -> Len > 0`, `MAIN_LINE.qty -> Len > 0`}},
		"Filter":  {"a list", []string{`(name -> Filter |$c| { true } -> Len) > 0`}},
		"Reduce":  {"a list", []string{`(name -> Reduce(0) |$a, $x| { $a }) == 0`, `(MAIN_LINE -> Reduce |$a, $x| { $a }) == 0`}},
		"Sort":    {"a list of values the total order ranks", []string{`LINES -> Sort -> First.qty > 0`}},
		"Join":    {"a list of strings", []string{`LINES -> Join(",") != ""`, `matrix -> Join(",") != ""`, `LINES -> Map |$l| { $l.qty } -> Join(",") != ""`}},
		"Sum":     {"a list of numbers", []string{`LINES -> Sum > 0`, `tags -> Sum > 0`, `CUSTOMERS -> Sum > 0`, `matrix -> Sum > 0`}},
		"Compare": {"a value the total order ranks", []string{`MAIN_LINE -> Compare("a") > 0`, `LINES -> Compare("a") > 0`}},
	} {
		wantIssue(t, receiverIssue(function, row.what), row.invs...)
	}
	wantIssue(t, receiverIssue("Join", "a list"), `name -> Join(",") != ""`)
	wantIssue(t, receiverIssue("Sum", "a list"), `MAIN_LINE.qty -> Sum > 0`)
	wantIssue(t, receiverIssue("Min", "a list"), `MAIN_LINE.qty -> Min == 1`)
	wantIssue(t, receiverIssue("Min", "a list of values the total order ranks"), `LINES -> Min != nil`)
	wantIssue(t, "E_INVALID_INVARIANT Min takes a scalar when it has an argument, and its receiver is a list", `tags -> Min("z") != ""`)
	wantIssue(t, "E_INVALID_INVARIANT Max ranks its receiver against its argument, and an instance cannot be ordered", `MAIN_LINE -> Max(1) != nil`)
	wantLoads(t,
		`name -> Upper == "N"`,
		`MAIN_LINE.qty -> Abs > 0`,
		`MAIN_LINE.qty -> Max(1) >= 1`,
		`name -> Compare("a") >= 0`,
		`REGION -> Compare("a") > 0`,
		`matrix -> Compare("a") > 0`,
		`["a", "b"] -> Join(",") == "a,b"`,
		`[1, 2] -> Sum == 3`,
		`tags -> Len > 0`,
		`name -> Len > 0`,
		`MAIN_LINE -> Len > 0`,
		`[LINES[0], LINES[0]] -> Unique -> Len == 1`,
		// a Vector's element is a number, as a List<Float>'s is
		`(vec -> Sum) > 0.0`,
		`vec -> All |$x| { $x > 0.0 }`,
		`matrix -> All |$r| { $r -> Sum > 0 }`,
	)
}

func TestStaticInvariant_AnArgumentIsWhatTheFunctionTakes(t *testing.T) {
	t.Parallel()
	argumentIssue := func(function, what, position string) string {
		return "E_INVALID_INVARIANT " + function + " takes " + what + " as its argument, and argument " + position + " is not one"
	}
	wantIssue(t, argumentIssue("TrimPrefix", "a string", "1"), `name -> TrimPrefix(1) != ""`, `name -> TrimPrefix(nil) != ""`)
	wantIssue(t, argumentIssue("TrimSuffix", "a string", "1"), `name -> TrimSuffix(1) != ""`)
	wantIssue(t, argumentIssue("StartsWith", "a string", "1"), `name -> StartsWith(1)`)
	wantIssue(t, argumentIssue("EndsWith", "a string", "1"), `name -> EndsWith(true)`)
	wantIssue(t, argumentIssue("Split", "a string", "1"), `name -> Split(1) -> Len > 0`)
	wantIssue(t, argumentIssue("Join", "a string", "1"), `tags -> Join(1) != ""`, `tags -> Join(nil) != ""`)
	wantIssue(t, argumentIssue("Replace", "a string", "1"), `name -> Replace(1, "b") != ""`, `name -> Replace(nil, "b") != ""`)
	wantIssue(t, argumentIssue("Replace", "a string", "2"), `name -> Replace("a", 1) != ""`)
	wantIssue(t, argumentIssue("Substring", "an integer", "1"), `name -> Substring("a") != ""`, `name -> Substring(nil) != ""`, `name -> Substring(vec[0]) == ""`)
	wantIssue(t, argumentIssue("Substring", "an integer", "2"), `name -> Substring(1, "b") != ""`, `name -> Substring(1, nil) != ""`)
	wantIssue(t, argumentIssue("Match", "a pattern literal", "1"), `name -> Match("nor") -> Len > 0`, `name -> Match(nil) -> Len > 0`)
	wantIssue(t, argumentIssue("Compare", "a value the total order ranks", "1"), `name -> Compare(MAIN_LINE) > 0`)
	wantLoads(t,
		`name -> TrimPrefix("n") != ""`,
		`name -> Substring(1) != ""`,
		`name -> Substring(1, 3) != ""`,
		`name -> Match(/n.*/) -> Len > 0`,
		`name -> Replace("n", "N") != ""`,
		`name -> Split(name) -> Len > 0`,
		`LINES -> Contains(LINES[0])`,
		`tags -> Contains(MAIN_LINE) == false`,
		// nil passes where the function takes any value
		`name -> Coalesce(nil) != ""`,
		`name -> Default(nil) != ""`,
		`tags -> Contains(nil) == false`,
		// a value of no known kind may be what the position takes
		`name -> Substring(tags -> Reduce(0) |$a, $b| { $a }) != ""`,
	)
}

// A wrong count is the call's one issue.
func TestStaticInvariant_ACallHoldsTheArgumentsAndLambdaTheFunctionTakes(t *testing.T) {
	t.Parallel()
	wantIssue(t, "E_INVALID_INVARIANT Split requires at least 1 argument(s)", `name -> Split -> Len > 0`)
	wantIssue(t, "E_INVALID_INVARIANT Substring accepts at most 2 argument(s)", `name -> Substring(1, 2, 3) != ""`)
	wantIssue(t, "E_INVALID_INVARIANT Min accepts at most 1 argument(s)", `tags -> Min("a", "b") != ""`)
	wantIssue(t, "E_INVALID_INVARIANT Default accepts at most 1 argument(s)", `(nil -> Default(1, "a")) == nil`, `(name -> Default(1, 2)) == nil`)
	wantIssue(t, "E_INVALID_INVARIANT Coalesce requires at least 1 argument(s)", `(name -> Coalesce) == nil`)
	wantIssue(t, "E_INVALID_INVARIANT All requires a lambda", `LINES -> All`)
	// a body that is nil is a body
	wantLoads(t, `(name -> Then |$n| { nil }) == nil`, `(name -> Then |$n| { _ }) == nil`)
}

func TestStaticInvariant_AStageIsJudgedByTheKindOfTheOneBefore(t *testing.T) {
	t.Parallel()
	wantIssue(t, receiverIssue("Upper", "a string"),
		`name -> Len -> Upper != ""`,
		`(tags -> Contains("a")) -> Upper != ""`,
		`(MAIN_LINE.qty -> Compare(1)) -> Upper != ""`,
		`(MAIN_LINE -> Then |$l| { $l.qty }) -> Upper != ""`,
		`(nil -> With |$x| { $x -> Upper }) == nil`,
		`(name != "" ? { MAIN_LINE.qty : MAIN_LINE.qty }) -> Upper != ""`,
		`(name =~ /n/) -> Upper != ""`,
		`(MAIN_LINE.qty > 0) -> Upper != ""`,
		`(!f1) -> Upper != ""`,
		`[1, 1.5] -> First -> Upper == ""`,
		`(matrix[0] -> Filter |$x| { true })[0] -> Upper == ""`,
		`(matrix[0] -> Compact)[0] -> Upper == ""`,
		`(matrix[0] -> Unique)[0] -> Upper == ""`,
		`(matrix[0] -> Sort)[0] -> Upper == ""`,
		`(matrix[0] -> Reverse)[0] -> Upper == ""`,
	)
	wantIssue(t, receiverIssue("Abs", "a number"),
		`name -> Upper -> Abs > 0`,
		`(name -> StartsWith("n")) -> Abs > 0`,
		`(name -> TypeOf) -> Abs > 0`,
		`(tags -> Join(",")) -> Abs > 0`,
		`(tags + [])[0] -> Abs > 0`,
		`([] + tags)[0] -> Abs > 0`,
		`(tags -> Default([]))[0] -> Abs > 0`,
		`(name != "" ? { name : name }) -> Abs > 0`,
		`(f1 ? { nil : name }) -> Abs > 0`,
		`(f1 ? { name : nil }) -> Abs > 0`,
		`(name + name) -> Abs == 1`,
		// the lower of a number and a boolean is the boolean
		`(vec[0] -> Min(true)) -> Abs == 1`,
	)
	// a list function over nil gives a list
	wantIssue(t, "E_INVALID_INVARIANT Default takes a fallback of its receiver's kind", `(nil -> Compact) -> Default(true)`)
	wantIssue(t, `E_INVALID_INVARIANT "x" is read from a list`, `(nil -> Reverse).x == 1`)
	// a refused stage gives its result no kind
	wantIssue(t, receiverIssue("Sort", "a list"), `((f1 -> Sort) + 1) == 1`)
	wantIssue(t, receiverIssue("Compact", "a list"), `(name -> Compact) -> Abs == 1`)
	wantIssue(t, receiverIssue("Len", "a string, a list or a map"), `(name -> IsNil) -> Len > 0`)
	wantLoads(t,
		`(name -> Len) -> Abs == 5`,
		`(name -> Upper) -> Len == 5`,
		`(name -> Substring(1)) -> Upper == "ORTH"`,
		`(name -> TypeOf) -> Upper == "STRING"`,
		`(tags -> Count |$t| { true }) -> Abs == 2`,
		`(tags -> Join(",")) -> Len > 0`,
		`(MAIN_LINE.qty -> Compare(1)) -> Abs == 1`,
		`(MAIN_LINE -> Then |$l| { $l.qty }) -> Abs > 0`,
		`(MAIN_LINE -> Then |$l| { $l.ITEM }).sku != ""`,
		`LINES -> Map |$l| { $l.qty } -> Sort -> First > 0`,
		`(name != "" ? { name : MAIN_LINE.qty }) -> Upper != ""`,
		// Then runs no body on nil, so its parameter is never nil
		`(nil -> Then |$x| { $x -> Upper }) == nil`,
		`(nil -> Then { $0 % 2 }) == nil`,
		// an element of the empty list has no known kind
		`[] -> All |$x| { !$x && $x % 2 == 0 }`,
	)
}

// Each row gives a function's result to one that refuses its kind, so a result the catalogue gives no kind loads.
func TestStaticInvariant_EveryFunctionsResultIsJudgedByItsKind(t *testing.T) {
	t.Parallel()
	results := map[string]string{
		"Count":      `LINES -> Count { true }`,
		"Len":        `name -> Len`,
		"Sum":        `LINES -> Map |$l| { $l.qty } -> Sum`,
		"Abs":        `MAIN_LINE.qty -> Abs`,
		"Floor":      `MAIN_LINE.qty -> Floor`,
		"Ceil":       `MAIN_LINE.qty -> Ceil`,
		"Round":      `MAIN_LINE.qty -> Round`,
		"Compare":    `name -> Compare("a")`,
		"All":        `LINES -> All |$l| { $l.qty > 0 }`,
		"Any":        `LINES -> Any |$l| { $l.qty > 0 }`,
		"AllOrNone":  `LINES -> AllOrNone |$l| { $l.qty > 0 }`,
		"Contains":   `LINES -> Contains(LINES[0])`,
		"StartsWith": `name -> StartsWith("n")`,
		"EndsWith":   `name -> EndsWith("h")`,
		"IsNil":      `name -> IsNil`,
		"Upper":      `name -> Upper`,
		"Lower":      `name -> Lower`,
		"Trim":       `name -> Trim`,
		"TrimPrefix": `name -> TrimPrefix("n")`,
		"TrimSuffix": `name -> TrimSuffix("h")`,
		"Join":       `tags -> Join(",")`,
		"Replace":    `name -> Replace("n", "N")`,
		"Substring":  `name -> Substring(1)`,
		"TypeOf":     `name -> TypeOf`,
	}
	refusals := map[expr.BuiltinResult][2]string{
		expr.ResultNumber:         {`-> Upper != ""`, receiverIssue("Upper", "a string")},
		expr.ResultReceiverNumber: {`-> Upper != ""`, receiverIssue("Upper", "a string")},
		expr.ResultString:         {`-> Abs > 0`, receiverIssue("Abs", "a number")},
		expr.ResultBoolean:        {`-> Abs > 0`, receiverIssue("Abs", "a number")},
	}
	names := string(yammmtest.Must(os.ReadFile("../internal/expr/testdata/builtin_names.txt")))
	for name := range strings.FieldsSeq(names) {
		function, ok := expr.LookupBuiltin(name)
		require.True(t, ok, name)
		refusal, ok := refusals[function.Result]
		if !ok {
			continue
		}
		if assert.Contains(t, results, name) {
			wantIssue(t, refusal[1], "("+results[name]+") "+refusal[0])
			delete(results, name)
		}
	}
	assert.Empty(t, results)
}

// internal/value.Order ranks a number below a string and nil below both. Max yields the lower when the higher
// is absent, so its result is of either kind.
func TestStaticInvariant_MinAndMaxYieldWhatTheTotalOrderRanks(t *testing.T) {
	t.Parallel()
	wantIssue(t, receiverIssue("Upper", "a string"), `(name -> Min(1)) -> Upper != ""`, `(MAIN_LINE.qty -> Max(1)) -> Upper != ""`)
	wantIssue(t, receiverIssue("Abs", "a number"), `(name -> Min("z")) -> Abs > 0`, `(1 -> Min(f1)) -> Abs > 0`)
	wantLoads(t,
		`(name -> Min(1)) -> Abs > 0`,
		`(name -> Min("z")) -> Upper != ""`,
		`(name -> Max(1)) -> Upper != ""`,
		`(name -> Max(1)) -> Abs > 0`,
		`(1 -> Max(name)) -> Abs > 0`,
		`!(f1 -> Max(name))`,
		`(MAIN_LINE.qty -> Max(1)) -> Abs > 0`,
		// a scalar of no known kind has no rank
		`((f1 ? { name : 1 }) -> Min(2)) -> Upper != ""`,
	)
}

func TestStaticInvariant_AnOperandIsWhatTheOperatorTakes(t *testing.T) {
	t.Parallel()
	// Each invariant is loaded on one goroutine, and the detector multiplies each load.
	raceskip.Skip(t)
	operandIssue := func(operator, what, operand string) string {
		return "E_INVALID_INVARIANT " + operator + " takes " + what + " as " + operand + ", and it is not one"
	}
	for _, op := range []string{"-", "*", "/"} {
		wantIssue(t, operandIssue(op, "a number", "its left operand"), `nil `+op+` 1 > 0`, `name `+op+` 1 > 0`)
		wantIssue(t, operandIssue(op, "a number", "its right operand"), `1 `+op+` tags > 0`)
	}
	for _, op := range []string{"&&", "||"} {
		wantIssue(t, operandIssue(op, "a boolean", "its left operand"), `name `+op+` f1`)
		wantIssue(t, operandIssue(op, "a boolean", "its right operand"), `f1 `+op+` 1`)
	}
	for _, op := range []string{"<", "<=", ">", ">="} {
		wantIssue(t, operandIssue(op, "a value the total order ranks", "its left operand"), `MAIN_LINE `+op+` 1`)
	}
	for _, op := range []string{"=~", "!~"} {
		wantIssue(t, operandIssue(op, "a string", "its left operand"), `tags `+op+` /a/`)
	}
	wantIssues(t, map[string][]string{
		`1 && 2`: {operandIssue("&&", "a boolean", "its left operand"), operandIssue("&&", "a boolean", "its right operand")},
	})
	wantIssue(t, operandIssue("%", "an integer", "its left operand"), `nil % 1 > 0`, `1.5 % 1 > 0`, `(name -> Then |$x| { $x % 2 }) == nil`,
		`(MAIN_LINE.qty + 1.5) % 2 == 0`, `(1.5 + MAIN_LINE.qty) % 2 == 0`, `(vec[0] * 2) % 2 == 0`, `(2 * vec[0]) % 2 == 0`,
		`vec[0] % 2 == 0`, `-(vec[0]) % 2 == 0`, `(1.5 -> Abs) % 2 == 0`, `(1.5 -> Floor) % 2 == 0`, `(1.5 -> Ceil) % 2 == 0`, `(1.5 -> Round) % 2 == 0`)
	wantIssue(t, operandIssue("%", "an integer", "its right operand"), `MAIN_LINE.qty % vec[0] == 0`)
	wantIssue(t, operandIssue("unary -", "a number", "its operand"), `(-nil) > 0`, `(-name) > 0`)
	wantIssue(t, operandIssue("!", "a boolean", "its operand"), `!name`)
	wantIssue(t, operandIssue("a conditional", "a boolean", "its condition"), `name ? { true : false }`)
	wantIssue(t, operandIssue("indexing", "an integer", "its index"), `tags["a"] == nil`, `tags[1.5] == nil`, `tags[vec[0]] == nil`)
	wantIssue(t, "E_INVALID_INVARIANT + takes two numbers, two strings or two lists",
		`(f1 + f2) != nil`, `(f1 + MAIN_LINE.qty) != nil`, `nil + 1 > 0`, `(name + nil) != ""`, `(MAIN_LINE + 1) != nil`, `REGION + "!" != ""`, `(name + 1) != nil`, `(1 + name) != nil`,
		// a boolean has no +, whatever stands beside it
		`(f1 + (tags -> Reduce(0) |$a, $x| { $a })) != nil`, `(f1 + ([] -> First)) == 1`, `([1, "a"][0] + f1) == 1`,
	)
	wantLoads(t,
		`([1] + [2]) -> First == 1`,
		`(tags + ["x"]) -> Len == 3`,
		`("a" + "b") -> Len == 2`,
		`LINES[0] != LINES[1]`,
		`(1 in [1]) == true`,
	)
}

func TestStaticInvariant_OnlyAListOrAStringIsIndexed(t *testing.T) {
	t.Parallel()
	wantIssue(t, "E_INVALID_INVARIANT a number cannot be indexed", `LINES[0].qty[0] > 0`, `1.5[0] > 0`, `vec[0][0] == nil`, `(MAIN_LINE.qty -> Default(1.5))[0] == nil`)
	wantIssue(t, "E_INVALID_INVARIANT a boolean cannot be indexed", `(name == "n")[0] != nil`)
	wantIssue(t, `E_INVALID_INVARIANT type "Line" cannot be indexed`, `MAIN_LINE[0] != nil`)
	wantIssue(t, "E_INVALID_INVARIANT the types the value may be (Item or Line) cannot be indexed", `(f1 ? { MAIN_LINE : MAIN_LINE.ITEM })[0] != nil`)
	wantIssue(t, "E_INVALID_INVARIANT a pattern literal stands only on the right of =~ or !~ and as the argument of Match", `/re/[0] != nil`)
	wantIssue(t, receiverIssue("Abs", "a number"), `name[0] -> Abs > 0`)
	wantLoads(t, `matrix[0][0] > 0`, `name[0] -> Upper != ""`, `(f1 ? { name : 1 })[0] != nil`)
}

// A nil guard yields one of its receiver and its alternatives, which agree in kind whatever their order.
func TestStaticInvariant_AGuardTakesAlternativesOfOneKind(t *testing.T) {
	t.Parallel()
	const mixed = `(f1 ? { note : MAIN_LINE.qty })`
	wantIssue(t, "E_INVALID_INVARIANT Default takes a fallback of its receiver's kind",
		`(tags -> Default("none") -> First) == nil`, `(name -> Default(1)) -> Upper == "A"`, `(tags -> Default([1]) -> First) == 1`, `LINES -> Default(["a", 1]) -> Len > 0`,
	)
	// a scalar of no known kind hides no disjoint alternative
	wantIssue(t, "E_INVALID_INVARIANT Coalesce takes a fallback of its receiver's kind",
		`(name -> Coalesce(1)) -> Upper == "A"`,
		`(name -> Coalesce(nil, 1)) -> Upper == "A"`,
		`(note -> Coalesce(`+mixed+`, 1)) -> Upper == "A"`,
		`(note -> Coalesce(1, `+mixed+`)) -> Upper == "A"`,
		`(note -> Coalesce(`+mixed+`, MAIN_LINE)) -> Upper == "A"`,
		`(note -> Coalesce(MAIN_LINE, `+mixed+`)) -> Upper == "A"`,
	)
	wantIssue(t, "E_INVALID_INVARIANT Lest takes a body of its receiver's kind",
		`name -> Lest { true }`, `(note -> Lest { 1 }) -> Upper == "A"`, `(extras -> Lest { "x" }) -> First == "x"`,
	)
	wantLoads(t,
		`(note -> Coalesce(`+mixed+`, "x")) -> Upper == "A"`,
		`(note -> Coalesce("x", `+mixed+`)) -> Upper == "A"`,
		`(name -> Coalesce(nil, "x")) -> Upper == "X"`,
		`(name -> Default("n")) -> Upper == "N"`,
		`(note -> Lest { "x" }) -> Upper == "X"`,
		`MAIN_LINE.qty -> Default(0) > -1`,
		`(tags -> Default(["x"]) -> First) == "x"`,
		// nil agrees with any receiver, and the empty list with any list
		`(tags -> Default(nil)) -> Len == 2`,
		`(LINES -> Default(nil)) -> Len > 0`,
		`(MAIN_LINE -> Default(nil)) != nil`,
		`(LINES -> Default([])) -> Len > 0`,
		`(CUSTOMERS -> Default([])) -> Len > 0`,
		`(extras -> Coalesce([]) -> Len) == 0`,
		`(f1 ? { nil : name }) -> Default("x") -> Upper == "X"`,
	)
}

func TestStaticInvariant_AUnionHoldsWhatEveryAlternativeDeclares(t *testing.T) {
	t.Parallel()
	wantLoads(t,
		`(ALT -> Default(OTHER)).at != ""`,
		`(ALT -> Default(OTHER)).id != ""`,
		`(ALT -> Default(OTHER)).score % 2 == 0`,
		`(OTHER -> Default(ALT)).at != ""`,
		`(OTHER -> Lest { ALT }).label != ""`,
		`(OTHER -> Coalesce(nil, ALT)).id != ""`,
		`(MAIN_LINE -> Default(MAIN_LINE.ITEM)).id != ""`,
		`(f1 ? { MAIN_LINE : MAIN_LINE.ITEM }).id != ""`,
		`(f1 ? { MAIN_LINE : nil }).id != ""`,
		`[MAIN_LINE, MAIN_LINE.ITEM] -> All |$x| { $x.id -> Len < 5 }`,
		`([[[MAIN_LINE]], ALT] -> Flatten -> Flatten -> First).id == "x"`,
		`(STAG -> Default(NTAG)).label != ""`,
		`STAG.tag -> Upper != ""`,
		`NTAG.tag -> Abs > 0`,
	)
	unknownIn := func(member, lacking, types string) string {
		return `E_UNKNOWN_PROPERTY unknown property "` + member + `" on type "` + lacking + `", one of the types the value may be (` + types + "),"
	}
	wantIssue(t, unknownIn("qty", "Item", "Item or Line"),
		`(MAIN_LINE -> Coalesce(MAIN_LINE.ITEM)).qty > 0`, `(f1 ? { MAIN_LINE : MAIN_LINE.ITEM }).qty > 0`, `(LINES -> Default([MAIN_LINE.ITEM]) -> First).qty > 0`,
	)
	wantIssue(t, unknownIn("sku", "Line", "Item or Line"), `(MAIN_LINE -> Default(MAIN_LINE.ITEM)).sku != ""`, `(MAIN_LINE -> Lest { LINES[0].ITEM }).sku != ""`)
	wantIssue(t, unknownIn("extra", "Other", "Alt or Other"), `(ALT -> Default(OTHER)).extra != ""`)
	wantIssue(t, unknownIn("other", "Alt", "Alt or Other"), `(OTHER -> Default(ALT)).other != ""`)
	wantIssue(t, `E_INVALID_INVARIANT the types the value may be (NumberTagged or StringTagged) declare "tag" with disjoint kinds`,
		`(STAG -> Default(NTAG)).tag -> Upper != ""`, `(NTAG -> Default(STAG)).tag != nil`,
	)
}

// unknown is of no known kind, since the check claims nothing of a seeded Reduce over a list that may hold an
// element.
func TestStaticInvariant_AMemberIsRefusedWhenAnAlternativeHasNone(t *testing.T) {
	t.Parallel()
	const unknown = `(tags -> Reduce(0) |$a, $t| { $a })`
	wantIssue(t, `E_INVALID_INVARIANT "id" is read from a value that may be an association's key`,
		`(PLACED_BY -> Default(`+unknown+`)).id == "x"`,
		`(PLACED_BY -> Coalesce(`+unknown+`)).id == "x"`,
		`(PLACED_BY -> Lest { `+unknown+` }).id == "x"`,
		`(f1 ? { PLACED_BY : `+unknown+` }).id == "x"`,
		`[PLACED_BY, `+unknown+`][0].id == "x"`,
		`((PLACED_BY -> Default(`+unknown+`)) -> Default(MAIN_LINE)).id == "x"`,
		`(f1 ? { PLACED_BY : MAIN_LINE }).id == "x"`,
		`(f1 ? { (f1 ? { note : MAIN_LINE }) : PLACED_BY }).id == "x"`,
		`([PLACED_BY, MAIN_LINE] -> Flatten -> First).id == "x"`,
	)
	wantIssue(t, `E_INVALID_INVARIANT "id" is read from a value that may be a scalar or a list`,
		`(note -> Default(`+unknown+`)).id == "x"`,
		`([1, MAIN_LINE] -> Flatten -> First).id == "x"`,
		`[1, MAIN_LINE][0].id == "x"`,
		`([[1, MAIN_LINE]] -> Flatten -> Flatten -> First).id == "x"`,
		`(f1 ? { tags : MAIN_LINE }).id == "x"`,
	)
	wantLoads(t,
		`(MAIN_LINE -> Default(`+unknown+`)).id == "x"`,
		// an empty list among the alternatives leaves nothing when flattened
		`([`+unknown+`, []] -> Flatten -> First).id == "x"`,
	)
}

// Min with a nil side, Then over nil, and First, Last and an index over a list known to be empty are always
// nil. That is no error by itself: the position after it judges it.
func TestStaticInvariant_AnAlwaysNilStageIsJudgedAsNil(t *testing.T) {
	t.Parallel()
	const (
		upper = "E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"
		abs   = "E_INVALID_INVARIANT Abs takes a number, and its receiver is not one"
	)
	wantIssues(t, map[string][]string{
		`(name -> Min(nil)) -> Upper != ""`:     {upper},
		`(nil -> Min(name)) -> Upper != ""`:     {upper},
		`(nil -> Then { name }) -> Upper != ""`: {upper},
		`([] -> First) -> Upper == "A"`:         {upper},
		`([] -> Last) -> Abs > 0`:               {abs},
		`(nil -> Last) -> Abs > 0`:              {abs},
		`[][0] -> Upper != ""`:                  {upper},
		`(nil -> Sort)[0] -> Abs > 0`:           {abs},
		`[][0][0] != nil`:                       {"E_INVALID_INVARIANT nil cannot be indexed"},
		`([] -> First)[0] != nil`:               {"E_INVALID_INVARIANT nil cannot be indexed"},
		`([] -> Map { $0 } -> Min) == nil`:      {"E_INVALID_INVARIANT Min takes a list that holds an element, and its receiver is not one"},
		`([] -> Flatten -> Max) == nil`:         {"E_INVALID_INVARIANT Max takes a list that holds an element, and its receiver is not one"},
		`(nil -> Map { $0 })[0] -> Abs > 0`:     {abs},
	})
	// Max is the join, since it yields the present side.
	wantLoads(t,
		`(name -> Min(nil)) == nil`,
		`(nil -> Then { name }) == nil`,
		`([] -> First) == nil`,
		`[][0] == nil`,
		`(name -> Max(nil)) -> Upper != ""`,
		`(nil -> Max(name)) -> Upper != ""`,
		`(name -> Then { name }) -> Upper != ""`,
		`(name -> With { name }) -> Upper != ""`,
		`(tags -> First) -> Upper != ""`,
		`([] -> Map { $0 } -> Len) == 0`,
		`([[1]] -> Flatten -> Min) == 1`,
	)
}

// Min and Max with no argument, and Reduce with no seed, error on a list of no element.
func TestStaticInvariant_AnEmptyReceiverIsRefusedAsNilIs(t *testing.T) {
	t.Parallel()
	// Each invariant is loaded on one goroutine, and the detector multiplies each load.
	raceskip.Skip(t)
	const (
		minEmpty    = "E_INVALID_INVARIANT Min takes a list that holds an element, and its receiver is not one"
		maxEmpty    = "E_INVALID_INVARIANT Max takes a list that holds an element, and its receiver is not one"
		reduceEmpty = "E_INVALID_INVARIANT Reduce takes a list that holds an element, and its receiver is not one"
	)
	wantIssues(t, map[string][]string{
		`([] -> Min) == nil`:                     {minEmpty},
		`([] -> Max) == nil`:                     {maxEmpty},
		`([] -> Reduce |$a, $x| { $a }) == nil`:  {reduceEmpty},
		`(nil -> Min) == nil`:                    {minEmpty},
		`(nil -> Reduce |$a, $x| { $a }) == nil`: {reduceEmpty},
		`(nil -> Sort -> Min) == nil`:            {minEmpty},
		`(nil -> Filter { true } -> Max) == nil`: {maxEmpty},
		`([] -> Map { $0 } -> Min) == nil`:       {minEmpty},
		`(nil -> Flatten -> Max) == nil`:         {maxEmpty},
		// an element that is nil, or that is the empty list, leaves nothing
		`([[]] -> Flatten -> Min) == nil`:                 {minEmpty},
		`([nil] -> Compact -> Min) == nil`:                {minEmpty},
		`([[nil]] -> Flatten -> Compact -> Min) == nil`:   {minEmpty},
		`([[], nil] -> Flatten -> Compact -> Min) == nil`: {minEmpty},
		`(tags -> Map { nil } -> Compact -> Min) == nil`:  {minEmpty},
		`(tags -> Map { [] } -> Flatten -> Min) == nil`:   {minEmpty},
		`([] -> Reverse -> Unique -> Sort -> Max) == nil`: {maxEmpty},
		`(([] + []) -> Min) == nil`:                       {minEmpty},
		`((f1 ? { [] : nil }) -> Min) == nil`:             {minEmpty},
		// a predicate that is always false keeps no element
		`(tags -> Filter { false } -> Min) == nil`:                                {minEmpty},
		`(tags -> Filter { 1 > 2 } -> Min) == nil`:                                {minEmpty},
		`(tags -> Filter { 1 > 1 } -> Min) == nil`:                                {minEmpty},
		`(tags -> Filter { 1 < 1 } -> Min) == nil`:                                {minEmpty},
		`(tags -> Filter { 1 >= 2 } -> Min) == nil`:                               {minEmpty},
		`(tags -> Filter { 2 <= 1 } -> Min) == nil`:                               {minEmpty},
		`(tags -> Filter { 1 == 2 } -> Min) == nil`:                               {minEmpty},
		`(tags -> Filter { (2 - 1) != 1 } -> Min) == nil`:                         {minEmpty},
		`($0 -> Filter { false } -> Min) == nil`:                                  {minEmpty},
		`((tags -> Reduce(0) |$a, $x| { $x }) -> Filter { false } -> Min) == nil`: {minEmpty},
		// a guard yields its receiver when that is never nil
		`([] -> Default([1]) -> Min) == nil`:                         {minEmpty},
		`([] -> Coalesce([1], [2]) -> Min) == nil`:                   {minEmpty},
		`([] -> Lest { [1] } -> Min) == nil`:                         {minEmpty},
		`(nil -> Default([]) -> Min) == nil`:                         {minEmpty},
		`(nil -> Coalesce(nil, [], [1]) -> Min) == nil`:              {minEmpty},
		`(tags -> Filter { false } -> Default(["a"]) -> Min) == nil`: {minEmpty},
		// with no element, a seeded Reduce is its seed
		`([] -> Reduce([]) |$a, $x| { [1] } -> Min) == nil`:  {minEmpty},
		`([] -> Reduce("a") |$a, $x| { $a } -> Abs) == nil`:  {"E_INVALID_INVARIANT Abs takes a number, and its receiver is not one"},
		`(nil -> Reduce(0) |$a, $x| { $a } -> Upper) == nil`: {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
	})
	// A seed, an argument, or a list that may hold an element loads.
	wantLoads(t,
		`([] -> Reduce(0) |$a, $x| { $a }) == 0`,
		`(nil -> Reduce(0) |$a, $x| { $a }) == 0`,
		`(nil -> Min(1)) == nil`,
		`(tags -> Min) != ""`,
		`([1] -> Max) == 1`,
		`(tags -> Filter { $0 != "" } -> Min) != ""`,
		`(tags -> Filter { true } -> Min) != ""`,
		`(tags -> Filter { 2 > 1 } -> Min) != ""`,
		`(tags -> Filter { 1 < 2 } -> Min) != ""`,
		`(tags -> Filter { 1 >= 1 } -> Min) != ""`,
		`(tags -> Filter { 1 <= 1 } -> Min) != ""`,
		`(tags -> Filter { 1 == 1 } -> Min) != ""`,
		`(tags -> Filter { 1 != 2 } -> Min) != ""`,
		// an element of no settled kind may be a list that holds nil
		`([[[nil], 1] -> Flatten -> Min -> Then { [] }] -> Flatten -> Min) == nil`,
		`([tags + (tags -> Reduce { $0 })] -> Flatten -> Map |$v| { $v -> Then { [] } } -> Flatten -> Min) == nil`,
		// nil among the elements is an element until Compact removes it
		`([nil] -> Min) == nil`,
		`([[], nil] -> Flatten -> Min) == nil`,
		`([[1], nil] -> Flatten -> Compact -> Min) == 1`,
		`([[1], []] -> Flatten -> Min) == 1`,
		// an optional receiver may be nil, so the fallback may be what it yields
		`(tags -> Default([]) -> Min) != ""`,
		`(tags -> Coalesce([], ["a"]) -> Min) != ""`,
		`((f1 ? { [] : ["a"] }) -> Min) != ""`,
		`([] -> Map { 1 } -> Join(",")) == ""`,
		// Reduce makes no claim over a receiver that may hold an element
		`(tags -> Reduce([]) |$a, $x| { $a } -> Min) == nil`,
	)
}

// The list is empty or nil, and it keeps its element's kind. A required one is never nil, so a guard over it
// yields it.
func TestStaticInvariant_AListBoundedToLengthZeroIsEmpty(t *testing.T) {
	t.Parallel()
	minEmpty, notNumbers := receiverIssue("Min", "a list that holds an element"), receiverIssue("Sum", "a list of numbers")
	wantIssues(t, map[string][]string{
		`(none -> Min) == nil`:                          {minEmpty},
		`(aliased -> Min) == nil`:                       {minEmpty},
		`($self.none -> Sort -> Min) == nil`:            {minEmpty},
		`(nested -> Flatten -> Min) == nil`:             {minEmpty},
		`(always -> Default(["a"]) -> Min) == nil`:      {minEmpty},
		`($self.always -> Lest { ["a"] } -> Min) == ""`: {minEmpty},
		`(none[0] -> Upper) == ""`:                      {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
		`(none -> Sum) == 0`:                            {notNumbers},
		`(none -> Default([1])) == nil`:                 {"E_INVALID_INVARIANT Default takes a fallback of its receiver's kind"},
		`none -> All { $0 % 2 == 0 }`:                   {"E_INVALID_INVARIANT % takes an integer as its left operand, and it is not one"},
		`(few -> Min) == nil`:                           nil,
		`(always -> Compact -> Sum) == 0`:               {notNumbers},
		`(always -> Flatten -> Sum) == 0`:               {notNumbers},
		`([always] -> Flatten -> Compact -> Sum) == 0`:  {notNumbers},
		`([none] -> Flatten -> Compact -> Sum) == 0`:    {notNumbers},
		`(nested -> Flatten -> Sum) == 0`:               {notNumbers},
		`((few + ([] -> Compact)) -> Sum) == 0`:         {notNumbers},
		`always -> Compact -> All { $0 -> Abs > 0 }`:    {"E_INVALID_INVARIANT Abs takes a number, and its receiver is not one"},
		`(always -> Compact -> Min) == ""`:              {minEmpty},
		`(none -> Default(["a"]) -> Min) == "a"`:        nil,
		`none -> Len == 0`:                              nil,
	})
}

// The check knows a value is never nil where a Then body over it is the constant 0 and not nil. The filter
// then keeps nothing, and Min refuses it.
func TestStaticInvariant_AValueIsKnownNeverNil(t *testing.T) {
	t.Parallel()
	// Each invariant is loaded on one goroutine, and the detector multiplies each load.
	raceskip.Skip(t)
	position := func(v string) string {
		return `(["z"] -> Filter |$z| { ((` + v + `) -> Then { 0 }) != 0 } -> Min) == "z"`
	}
	refused := map[string][]string{}
	for _, v := range []string{
		`1`, `"a"`, `1.5`, `true`, `[]`, `[nil]`, `-(1.5)`, `!f1`, `f1 && f1`, `name == nil`, `name =~ /a/`, `1 in tags`, `1 + 1.5`, `"a" + "b"`, `tags + []`, `$self`,
		`MAIN_LINE.qty + 1`, `MAIN_LINE.qty % 2`, `name < "b"`, `MAIN_LINE.qty + 1.5`, `(f1 ? { 1 : "a" }) + 1`, `(tags -> Reduce(0) |$a, $x| { $x }) + 1`,
		`-(MAIN_LINE.qty)`, `-(tags -> Reduce(0) |$a, $x| { $x })`, `vec -> Min`, `(tags -> Reduce(0) |$a, $x| { $x }) -> Filter { true }`,
		`tags -> Len`, `1.5 -> Abs`, `1 -> Abs`, `"a" -> Upper`, `nil -> IsNil`, `tags -> Map { $0 }`, `tags -> Sort`, `tags -> Filter { true }`,
		`tags -> Compact -> Min`, `[name] -> Compact -> Min`, `tags -> Min`, `"a" -> Match(/b/)`, `"a" -> Split(",")`, `"a" -> Split(",") -> Min`,
		`[[1]] -> Flatten`, `[[1]] -> Flatten -> Min`, `[1, ["a"]] -> Flatten -> Min`, `(f1 ? { ["a"] : ([[]] -> Flatten) }) -> Min`, `[1] -> Flatten -> Min`, `[] -> Reduce("a") |$a, $x| { $a }`, `nil -> With { 1 }`, `1 -> Then { 2 }`,
		`name -> Default("a")`, `name -> Coalesce(nil, "a", name)`, `name -> Lest { "a" }`, `f1 ? { 1 : 2 }`,
		`name -> Max(1)`, `1 -> Max(name)`, `1 -> Min("a")`, `"a" -> Min(1)`, `1 -> Min(2)`,
	} {
		refused[position(v)] = []string{"E_INVALID_INVARIANT Min takes a list that holds an element, and its receiver is not one"}
	}
	wantIssues(t, refused)
	var loads []string
	for _, v := range []string{
		`nil`, `name`, `tags`, `f1`, `LINES`, `MAIN_LINE`, `MAIN_LINE.qty`, `tags -> First`, `tags -> Last`, `tags[0]`, `"a"[0]`, `[nil] -> Min`,
		`[["a"], nil] -> Flatten -> Min`, `[[nil], 1] -> Flatten -> Min`, `tags -> Reduce("a") |$a, $x| { $a }`, `nil -> With |$v| { $v }`, `name -> Then { 1 }`,
		`MAIN_LINE.id`, `[1, "a"][0]`, `[1, "a"][0][0]`, `vec`, `1 -> Then { name }`, `name -> Default(name)`, `name -> Lest { nil }`, `f1 ? { 1 : nil }`, `f1 ? { nil : 1 }`,
		`MAIN_LINE.qty -> Min(3)`, `3 -> Min(MAIN_LINE.qty)`, `name -> Min(1)`, `1 -> Min(name)`, `name -> Max(name)`,
	} {
		loads = append(loads, position(v))
	}
	wantLoads(t, loads...)
	wantIssues(t, map[string][]string{
		// the parameter of a Then body
		`(tags -> Then |$t| { ` + position(`$t`) + ` }) == nil`: {"E_INVALID_INVARIANT Min takes a list that holds an element, and its receiver is not one"},
	})
}

// A float divided by zero is no error, and the check does not know that an Integer property is no float. So `/`
// by zero is refused only when its left operand is an integer constant too.
func TestStaticInvariant_AConstantIntegerDivisionByZeroIsRefused(t *testing.T) {
	t.Parallel()
	const (
		div = "E_INVALID_INVARIANT integer division by zero"
		mod = "E_INVALID_INVARIANT modulo by zero"
	)
	wantIssues(t, map[string][]string{
		`1 / 0 == 0`:                 {div},
		`-1 / -0 == 0`:               {div},
		`1 % 0 == 0`:                 {mod},
		`MAIN_LINE.qty % 0 == 0`:     {mod},
		`MAIN_LINE.qty % -0 == 0`:    {mod},
		`(1 / 0 + 2 % 0) == 0`:       {div, mod},
		`LINES -> All { 1 / 0 > 0 }`: {div},
	})
	wantLoads(t,
		`(1.0 / 0) > 0`,
		`(1 / 0.0) > 0`,
		`(MAIN_LINE.qty / 0) == 0`,
		`(1 / MAIN_LINE.qty) > 0`,
		`(MAIN_LINE.qty % MAIN_LINE.qty) == 0`,
		`(1 / 2) == 0`,
		`(1 % 2) == 1`,
	)
}

func TestStaticInvariant_ADivisionByZeroIsJudgedOnce(t *testing.T) {
	t.Parallel()
	const (
		integerLeft = "E_INVALID_INVARIANT % takes an integer as its left operand, and it is not one"
		mod         = "E_INVALID_INVARIANT modulo by zero"
		div         = "E_INVALID_INVARIANT integer division by zero"
	)
	wantIssues(t, map[string][]string{
		`1.5 % 0 == 0`:              {integerLeft},
		`"a" % 0 == 0`:              {integerLeft},
		`nil % 0 == 0`:              {integerLeft},
		`MAIN_LINE.qty % -(0) == 0`: {mod},
		`-(1) / -(-(0)) == 0`:       {div},
		// a literal the check reports on its own is the one break
		`/a/ % 0 == 0`:       {"E_INVALID_INVARIANT a pattern literal stands only on the right of =~ or !~ and as the argument of Match"},
		`(/(/ % 0) == 0`:     {"E_INVALID_INVARIANT invalid regexp literal: error parsing regexp: missing closing ): `(`"},
		"\"a\xff\" % 0 == 0": {"E_SYNTAX invalid UTF-8 encoding"},
	})
	wantLoads(t, `(MAIN_LINE.qty % -(2)) == 1`, `(-(1) / 2) == 0`)
}

// The check folds by the evaluator's own arithmetic, so a fold that overflows or divides by zero is refused.
func TestStaticInvariant_AnIntegerConstantIsFolded(t *testing.T) {
	t.Parallel()
	const (
		mod      = "E_INVALID_INVARIANT modulo by zero"
		div      = "E_INVALID_INVARIANT integer division by zero"
		overflow = "E_INVALID_INVARIANT integer overflow in "
	)
	wantIssues(t, map[string][]string{
		`MAIN_LINE.qty % (1 - 1) == 0`:                   {mod},
		`MAIN_LINE.qty % (9223372036854775807 + 1) == 0`: {overflow + "+"},
		// A refused fold is no known fact, so nothing is refused by it.
		`(["z"] -> Filter |$z| { ((9223372036854775807 + 1) -> Then { 0 }) != 0 } -> Min) == "z"`: {overflow + "+"},
		`MAIN_LINE.qty % (4 % 2) == 0`:                                         {mod},
		`MAIN_LINE.qty % (2 * 3 - 6) == 0`:                                     {mod},
		`1 / (2 + -2) == 0`:                                                    {div},
		`9223372036854775807 + 1 > 0`:                                          {overflow + "+"},
		`-9223372036854775808 - 1 < 0`:                                         {overflow + "-"},
		`9223372036854775807 * 2 > 0`:                                          {overflow + "*"},
		`-9223372036854775808 / -1 > 0`:                                        {overflow + "/"},
		`-(-9223372036854775808) > 0`:                                          {overflow + "unary -"},
		`MAIN_LINE.qty % -(-9223372036854775808) == 0`:                         {overflow + "unary -"},
		`MAIN_LINE.qty % (9223372036854775807 + 1 - 9223372036854775807) == 0`: {overflow + "+"},
		`f1 == nil || 9223372036854775807 + 1 > 0`:                             {overflow + "+"},
		// a value that is one constant whichever alternative it takes
		`MAIN_LINE.qty % (f1 ? { 0 : 1 - 1 }) == 0`:              {mod},
		`MAIN_LINE.qty % (0 -> Default(5)) == 0`:                 {mod},
		`MAIN_LINE.qty % (nil -> Default(0)) == 0`:               {mod},
		`MAIN_LINE.qty % ([] -> Reduce(0) |$a, $x| { $a }) == 0`: {mod},
		`MAIN_LINE.qty % (5 -> With { 0 }) == 0`:                 {mod},
		`MAIN_LINE.qty % (5 -> Then { 0 }) == 0`:                 {mod},
	})
	wantLoads(t,
		`MAIN_LINE.qty % (2 - 1) == 0`,
		`-9223372036854775808 % -1 == 0`,
		`9223372036854775807 + -1 > 0`,
		`MAIN_LINE.qty % (f1 ? { 0 : 1 }) == 0`,
		`(MAIN_LINE.qty + 9223372036854775807) > 0`,
		// a float is never folded
		`(1.0e308 * 10.0) > 0`,
		`(9223372036854775807 + 1.0) > 0`,
		`(1 / (1.0 - 1.0)) > 0`,
		// a function's result, a list's element and a lambda's parameter are no constants
		`MAIN_LINE.qty % (0 -> Abs) == 0`,
		`MAIN_LINE.qty % ([0] -> Min) == 0`,
		`0 -> With |$z| { MAIN_LINE.qty % $z == 0 }`,
		`MAIN_LINE.qty % (0 -> Min(0)) == 0`,
		`MAIN_LINE.qty % (1.5 -> Min(1)) == 0`,
		`tags[1.5 -> Min(1)] == nil`,
		`(tags -> Filter { (false -> Min(1)) } -> Min) == nil`,
		`(tags -> Filter { (1 -> Min(false)) } -> Min) == nil`,
		`(tags -> Filter { (false -> Max(false)) } -> Min) == nil`,
		// nor is a value that is the constant or nil
		`MAIN_LINE.qty % (f1 -> Then { 0 }) == 0`,
		`MAIN_LINE.qty % (f1 ? { 0 : nil }) == 0`,
		// a boolean operator is not folded
		`(tags -> Filter { !true } -> Min) == nil`,
	)
}

// A variable that a misspelt function might bind is not judged beside the name.
func TestStaticInvariant_AnUnboundNumericVariableIsNil(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`$0 + 1 > 0`:                                      {"E_INVALID_INVARIANT + takes two numbers, two strings or two lists"},
		`$0 -> Upper != ""`:                               {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
		`$7[0] != nil`:                                    {"E_INVALID_INVARIANT nil cannot be indexed"},
		`tags -> All |$t| { $0 -> Upper != "" }`:          {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
		`tags -> All { $1 -> Upper != "" }`:               {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
		`(tags -> reduce { $0 + $1 }) == nil`:             {`E_INVALID_INVARIANT unknown function "reduce"`},
		`(tags -> reduce |$a| { $a + $1 }) == nil`:        {`E_INVALID_INVARIANT unknown function "reduce"`},
		`(tags -> reduce |$a| { $0 + $a }) == nil`:        {`E_INVALID_INVARIANT unknown function "reduce"`},
		`(tags -> reduce |$a, $b, $c| { $c + 1 }) == nil`: {`E_INVALID_INVARIANT unknown function "reduce"`},
		`(tags -> Len { $0 + 1 }) == nil`:                 {"E_INVALID_INVARIANT Len does not accept a lambda"},
	})
	wantLoads(t,
		`$0 == nil`,
		`$0 -> Len == 0`,
		`tags -> All { $0 -> Upper != "" }`,
		`(tags -> Reduce("") { $0 + $1 }) != ""`,
	)
}

// Filter, Count, All, Any and AllOrNone read their body as a boolean. A body of unknown kind loads.
func TestStaticInvariant_APredicateBodyIsABoolean(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`tags -> All { ["a", "b"] }`:            {"E_INVALID_INVARIANT All takes a boolean as its body, and it is not one"},
		`tags -> Any |$t| { $t }`:               {"E_INVALID_INVARIANT Any takes a boolean as its body, and it is not one"},
		`(tags -> Filter { nil } -> Len) == 0`:  {"E_INVALID_INVARIANT Filter takes a boolean as its body, and it is not one"},
		`(tags -> Count { 1 }) == 0`:            {"E_INVALID_INVARIANT Count takes a boolean as its body, and it is not one"},
		`LINES -> AllOrNone |$l| { $l }`:        {"E_INVALID_INVARIANT AllOrNone takes a boolean as its body, and it is not one"},
		`LINES -> All |$l| { $l.qty }`:          {"E_INVALID_INVARIANT All takes a boolean as its body, and it is not one"},
		`CUSTOMERS -> Any |$c| { $c -> Upper }`: {"E_INVALID_INVARIANT Any takes a boolean as its body, and it is not one"},
	})
	wantLoads(t,
		`tags -> All { $0 != "" }`,
		`LINES -> Any |$l| { $l.qty > 0 }`,
		`[] -> All { $0 }`,
		`tags -> All { f1 }`,
		`(tags -> Count { true }) >= 0`,
		`tags -> All { (tags -> Reduce(0) |$a, $b| { $a }) }`,
		`(tags -> Map { $0 -> Len } -> Sum) >= 0`,
	)
}

func TestStaticInvariant_MinAndMaxTakeAScalarArgument(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`(name -> Min(MAIN_LINE)) != nil`: {"E_INVALID_INVARIANT Min takes a scalar the total order ranks as its argument, and argument 1 is not one"},
		`(name -> Max(tags)) != nil`:      {"E_INVALID_INVARIANT Max takes a scalar the total order ranks as its argument, and argument 1 is not one"},
		`(name -> Min([1])) != nil`:       {"E_INVALID_INVARIANT Min takes a scalar the total order ranks as its argument, and argument 1 is not one"},
		// a composite key is a list of strings
		`(name -> Max(REGION)) != nil`:      {"E_INVALID_INVARIANT Max takes a scalar the total order ranks as its argument, and argument 1 is not one"},
		`(name -> Min(nil -> Sort)) != nil`: {"E_INVALID_INVARIANT Min takes a scalar the total order ranks as its argument, and argument 1 is not one"},
	})
	wantLoads(t,
		`(name -> Max("a")) != nil`,
		`(name -> Min(nil)) == nil`,
		`(name -> Max(PLACED_BY)) != nil`,
		`(name -> Max(tags[0])) != nil`,
		`(name -> Max(tags -> Reduce(0) |$a, $b| { $a })) != nil`,
	)
}

func TestStaticInvariant_InNamesItsRightOperand(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`"a" in name`:      {"E_INVALID_INVARIANT in takes a list as its right operand, and it is not one"},
		`"a" in MAIN_LINE`: {"E_INVALID_INVARIANT in takes a list as its right operand, and it is not one"},
	})
	wantLoads(t, `"a" in tags`, `("a" in nil) == false`)
}

// The body is read as an unknown function's is: its parameters, or $0, have no known kind.
func TestStaticInvariant_ALambdaOnABuiltinThatTakesNoneIsRead(t *testing.T) {
	t.Parallel()
	const lenLambda = "E_INVALID_INVARIANT Len does not accept a lambda"
	wantIssues(t, map[string][]string{
		`(tags -> Len { $0.nope + undefinedName }) > 0`: {lenLambda, `E_UNKNOWN_PROPERTY unknown property "undefinedName"`},
		`(tags -> Len |$x| { $x + $nope }) > 0`:         {lenLambda, "E_INVALID_INVARIANT undefined variable $nope"},
		`(tags -> Len { name -> Abs }) > 0`:             {"E_INVALID_INVARIANT Abs takes a number, and its receiver is not one", lenLambda},
		`(tags -> Len |$x| { $x -> Upper }) > 0`:        {lenLambda},
		`(tags -> Len { $0 -> Upper }) > 0`:             {lenLambda},
		// the body's $0 is its own, of no known kind, not the outer string
		`tags -> All { ($0 -> Len { $0 -> Abs }) > 0 }`:               {lenLambda},
		`LINES -> All |$l| { (tags -> Len { $l.qty -> Upper }) > 0 }`: {lenLambda, "E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
	})
}

// No parameter in the refused lambda's body is judged, and a name nothing binds is a mistake of its own.
func TestStaticInvariant_AMisshapenLambdaIsOneIssue(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`(tags -> Reduce("") |$1| { $0 + $1 }) != ""`:              {"E_INVALID_INVARIANT Reduce binds $1 twice"},
		`(tags -> Reduce("") |$a, $b, $c| { $a + $b + $c }) != ""`: {"E_INVALID_INVARIANT Reduce accepts at most 2 lambda parameter(s)"},
		`tags -> All |$0, $1| { $1 -> Upper != "" }`:               {"E_INVALID_INVARIANT All accepts at most 1 lambda parameter(s)"},
		`tags -> All |$a, $b| { $b -> Upper != "" }`:               {"E_INVALID_INVARIANT All accepts at most 1 lambda parameter(s)"},
		`(name -> Lest |$0| { $0 -> Upper }) != ""`:                {"E_INVALID_INVARIANT Lest accepts at most 0 lambda parameter(s)"},
		`tags -> All |$a, $b| { $zz == $b }`:                       {"E_INVALID_INVARIANT All accepts at most 1 lambda parameter(s)", "E_INVALID_INVARIANT undefined variable $zz"},
	})
}

func TestStaticInvariant_APatternPositionDrawsOneIssue(t *testing.T) {
	t.Parallel()
	const (
		matchRight = "E_INVALID_INVARIANT =~ takes a pattern literal as its right operand, and it is not one"
		matchArg   = "E_INVALID_INVARIANT Match takes a pattern literal as its argument, and argument 1 is not one"
		stray      = "E_INVALID_INVARIANT a pattern literal stands only on the right of =~ or !~ and as the argument of Match"
	)
	wantIssues(t, map[string][]string{
		`name =~ (f1 ? { /a/ : /b/ })`:                   {matchRight},
		`name =~ nope`:                                   {matchRight, `E_UNKNOWN_PROPERTY unknown property "nope"`},
		`name !~ [/a/, /b/][0]`:                          {"E_INVALID_INVARIANT !~ takes a pattern literal as its right operand, and it is not one"},
		`(name -> Match(f1 ? { /a/ : /b/ }) -> Len) > 0`: {matchArg},
		`(name -> Match([/a/] -> First) -> Len) > 0`:     {matchArg},
		// a pattern literal elsewhere still draws its issue, once per invariant
		`(f1 ? { /a/ : /b/ }) == nil`:                {stray},
		`name =~ /a/ && /b/ == nil`:                  {stray},
		`/a/.x == 1`:                                 {stray},
		`name =~ (f1 ? { /a/ : /b/ }) && /c/ == nil`: {matchRight, stray},
		"name =~ \"a\xff\"":                          {"E_SYNTAX invalid UTF-8 encoding"},
		"(name -> Match(\"a\xff\") -> Len) > 0":      {"E_SYNTAX invalid UTF-8 encoding"},
		`name !~ /(/`:                                {"E_INVALID_INVARIANT invalid regexp literal: error parsing regexp: missing closing ): `(`"},
	})
}

// The check does not know which of the two the value is, and the order of its alternatives must not matter.
func TestStaticInvariant_AScalarOrAListHasNoMember(t *testing.T) {
	t.Parallel()
	const (
		none  = `E_INVALID_INVARIANT "b" is read from a value that has no members`
		mayBe = `E_INVALID_INVARIANT "b" is read from a value that may be a scalar or a list`
	)
	wantIssues(t, map[string][]string{
		`(f1 ? { 1 : tags }).b == nil`:                        {none},
		`(f1 ? { tags : 1 }).b == nil`:                        {none},
		`([1, tags, nil] -> First).b == nil`:                  {none},
		`(f1 ? { (f1 ? { tags : 1 }) : "a" }).b == nil`:       {none},
		`([[1], "a"] -> Compact -> All { $0.b == nil })`:      {none},
		`(f1 ? { (f1 ? { 1 : tags }) : MAIN_LINE }).b == nil`: {mayBe},
		`(f1 ? { MAIN_LINE : (f1 ? { 1 : tags }) }).b == nil`: {mayBe},
	})
	wantLoads(t,
		`((f1 ? { 1 : tags }) -> Len) == 1`,
		`((f1 ? { 1 : tags }) -> Abs) == 1`,
		`((f1 ? { 1 : tags }) + 1) == 1`,
		`([1] + (f1 ? { 1 : tags })) -> Len == 1`,
		`([1] + (tags -> Reduce(0) |$a, $x| { $x })) -> Len == 1`,
		`(f1 ? { 1 : tags })[0] == 1`,
		`f1 ? { true : tags }`,
	)
}

// Flattened, a list holds what its lists hold, so a member is read from it only when each holds instances.
func TestStaticInvariant_AMixedListFlattensToWhatItsListsHold(t *testing.T) {
	t.Parallel()
	const (
		none  = `E_INVALID_INVARIANT "b" is read from a value that has no members`
		mayBe = `E_INVALID_INVARIANT "qty" is read from a value that may be a scalar or a list`
	)
	wantIssues(t, map[string][]string{
		`([["a"], 1] -> Flatten -> First).b == nil`:                                      {none},
		`([tags, 1] -> Flatten -> First).b == nil`:                                       {none},
		`([[["a"], 1]] -> Flatten -> Flatten -> First).b == nil`:                         {none},
		`([[[1], 1], [["a"]]] -> Flatten -> Flatten -> First).b`:                         {none},
		`([[1, []], "a"] -> Flatten -> Flatten -> First).b == nil`:                       {none},
		`([PLACED_BY, ["a"]] -> Flatten -> First).b == nil`:                              {`E_INVALID_INVARIANT "b" is read through an association`},
		`([[MAIN_LINE], 1] -> Flatten -> First).qty != nil || true`:                      {mayBe},
		`([1, [MAIN_LINE]] -> Flatten -> First).qty != nil || true`:                      {mayBe},
		`[LINES, 1] -> Flatten -> Filter |$l| { $l != 1 } -> All |$l| { $l.qty != nil }`: {mayBe},
		`([LINES, name] -> Flatten -> First).qty != nil || true`:                         {mayBe},
		`([LINES, PLACED_BY] -> Flatten -> First).qty != nil || true`:                    {`E_INVALID_INVARIANT "qty" is read from a value that may be an association's key`},
		`([[[MAIN_LINE], 1]] -> Flatten -> Flatten -> First).qty != nil || true`:         {mayBe},
		`(([[MAIN_LINE], 1] + [tags]) -> Flatten -> First).qty != nil || true`:           {mayBe},
	})
	wantLoads(t,
		`([[MAIN_LINE], LINES] -> Flatten -> First).qty != nil || true`,
		`([[MAIN_LINE], 1] -> Flatten -> First) -> Default(MAIN_LINE) != nil`,
	)
}

func TestStaticInvariant_AGuardComparesEveryAlternative(t *testing.T) {
	t.Parallel()
	const (
		def      = "E_INVALID_INVARIANT Default takes a fallback of its receiver's kind"
		coalesce = "E_INVALID_INVARIANT Coalesce takes fallbacks of one kind"
	)
	wantIssues(t, map[string][]string{
		`(tags -> Filter { false } -> Default([1])) == nil`:            {def},
		`(tags -> Filter { false } -> Compact -> Default([1])) == nil`: {def},
		`(tags -> Filter { false } -> Flatten -> Default([1])) == nil`: {def},
		`(nil -> Coalesce("a", 1)) == "a"`:                             {coalesce},
		`((f1 ? { note : 1 }) -> Coalesce("a", 1)) == "a"`:             {coalesce},
	})
	wantLoads(t,
		`(tags -> Filter { false } -> Default(["b"])) == nil`,
		`([nil] -> Compact -> Default([1])) == nil`,
		`([[]] -> Flatten -> Default([1])) == nil`,
	)
}

func TestLoad_AnInvariantOverAnUnknownTargetDrawsOnlyTheRootCause(t *testing.T) {
	t.Parallel()
	issues := issuesOfSource(t, "schema \"u\"\n\ntype K {\n\tid String primary\n\t*-> ONE (one) Missing\n\t! \"m\" ONE + 1 > 0\n}\n")
	if assert.Len(t, issues, 1) {
		assert.Equal(t, schema.E_UNKNOWN_TYPE, issues[0].Code())
	}
}

// The key is unsettled when it is refused, when an unresolved supertype may add a co-key, or when a member
// lost to a syntax error may be one.
func TestLoad_AnUnsettledKeyTypesNoAssociationKey(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		target string
		want   map[diagnostic.Code]int
	}{
		"a refused key": {
			target: "type T {\n    id Integer primary\n    k String primary\n}\n",
			want:   map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1},
		},
		"an unresolved supertype": {
			target: "type T extends Nope {\n    k String primary\n}\n",
			want:   map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"a member lost to a syntax error": {
			target: "type T {\n    k String primary\n    %%% lost\n}\n",
			want:   map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + tt.target +
				"type H {\n    id String primary\n    --> REL (many) T\n    ! \"inlist\" \"x\" in REL[0]\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, tt.want)
		})
	}
}

const typeTTwoKeys = "type T {\n    id String primary\n    n Integer primary\n}\n"

// An association evaluates to a key, never to an instance, so a member read through it is refused whatever
// the key turns out to be.
func TestLoad_AMemberReadThroughAnUnsettledKeyIsRefused(t *testing.T) {
	t.Parallel()
	const rejected = typeTTwoKeys
	tests := map[string]struct {
		target, read string
		cause        diagnostic.Code
	}{
		"an unresolved supertype":        {"type T extends Nope {\n    id String primary\n}\n", "R.id", schema.E_UNKNOWN_TYPE},
		"through Default":                {rejected, "(R -> Default(\"x\")).name", schema.E_INVALID_PRIMARY_KEY_TYPE},
		"through Coalesce":               {rejected, "(R -> Coalesce(\"x\")).name", schema.E_INVALID_PRIMARY_KEY_TYPE},
		"through a conditional":          {rejected, "(true ? { R : \"x\" }).name", schema.E_INVALID_PRIMARY_KEY_TYPE},
		"through a list literal's index": {rejected, "[R][0].name", schema.E_INVALID_PRIMARY_KEY_TYPE},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + tt.target +
				"type S {\n    id String primary\n    --> R (one) T\n    ! \"k\" " + tt.read + " == \"x\"\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, map[diagnostic.Code]int{tt.cause: 1, schema.E_INVALID_INVARIANT: 1})
		})
	}
}

const qDecl = "part type Q {\n    q String\n}\n"

// A member read fails on the input that selects the key, whatever the other alternatives are.
func TestLoad_AMemberIsNotReadFromAValueThatMayBeAKey(t *testing.T) {
	t.Parallel()
	const (
		settled   = typeTSpaced
		unsettled = typeTTwoKeys
		part      = qDecl
	)
	tests := map[string]struct {
		target, read string
		want         map[diagnostic.Code]int
	}{
		"a conditional over a settled key":            {settled, "(true ? { R : (PS -> Reduce { $1 }) }).q", map[diagnostic.Code]int{schema.E_INVALID_INVARIANT: 1}},
		"a conditional, the key second":               {settled, "(true ? { (PS -> Reduce { $1 }) : R }).q", map[diagnostic.Code]int{schema.E_INVALID_INVARIANT: 1}},
		"a guard over a settled key":                  {settled, "(R -> Default(PS -> Reduce { $1 })).q", map[diagnostic.Code]int{schema.E_INVALID_INVARIANT: 1}},
		"a settled key beside an instance":            {settled, "(true ? { R : P }).q", map[diagnostic.Code]int{schema.E_INVALID_INVARIANT: 1}},
		"a conditional over an unsettled key":         {unsettled, "(true ? { R : (PS -> Reduce { $1 }) }).q", map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_INVALID_INVARIANT: 1}},
		"an unsettled key beside a list":              {unsettled, "(true ? { R : PS }).q", map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_INVALID_INVARIANT: 1}},
		"an unsettled key after a scalar and a list":  {unsettled, "([1, PS, R] -> First).q", map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_INVALID_INVARIANT: 1}},
		"an unsettled key before a scalar and a list": {unsettled, "([R, 1, PS] -> First).q", map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_INVALID_INVARIANT: 1}},
		"an unsettled key beside nil":                 {unsettled, "(true ? { R : nil }).q", map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_INVALID_INVARIANT: 1}},
		"keys flattened":                              {unsettled, "([R] -> Flatten -> First).q", map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_INVALID_INVARIANT: 1}},
		"an unsettled key beside instances flattened": {unsettled, "([R, PS] -> Flatten -> First).q", map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_INVALID_INVARIANT: 1}},
		"an unsettled key beside an instance":         {unsettled, "(true ? { R : P }).q", map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_INVALID_INVARIANT: 1}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + tt.target + part +
				"type S {\n    id String primary\n    --> R (one) T\n    *-> P (one) Q\n    *-> PS (many) Q\n    ! \"k\" " + tt.read + " == \"x\"\n}\n"
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), body, "main.yammm", schema.WithWarnings(warn))
			})
			wantCounts(t, res, tt.want)
			if tt.want[schema.E_INVALID_INVARIANT] > 0 {
				assert.Contains(t, res.String(), "an association evaluates to the target key")
			}
		})
	}
}

// An unsettled key is a string or a list of strings, so no position that either may stand at refuses it.
func TestLoad_AnUnsettledKeyIsJudgedByNoPosition(t *testing.T) {
	t.Parallel()
	for _, read := range []string{
		`(R -> Upper) == ""`, `(R -> Len) == 1`, `(R -> Join(",")) == ""`, `(R -> Sort -> First) == ""`, `(R[0] -> Upper) == ""`,
		`R`, `(R + ["a"]) -> Len == 1`, `(["a"] + R) -> Len == 1`, `(R + "a") == ""`, `"a" in R`, `R < "b"`, `(R -> Compare("a")) == 0`, `(R -> Min("a")) == ""`, `(R -> Default(["a"])) != nil`,
		`RS -> All |$r| { $r -> Upper != "" }`, `(RS -> Join(",")) == ""`, `(RS -> Flatten -> First) == ""`, `(RS -> Sort -> Len) == 1`,
	} {
		t.Run(read, func(t *testing.T) {
			t.Parallel()
			body := twoKeysSchema +
				"type S {\n    id String primary\n    --> R (one) T\n    --> RS (many) T\n    ! \"k\" " + read + "\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1})
		})
	}
}

// The key is never an instance, whatever its shape.
func TestLoad_AnUnsettledKeyTakesNoInstanceFallback(t *testing.T) {
	t.Parallel()
	for _, read := range []string{"(R -> Default(P)) != nil", "(P -> Default(R)) != nil"} {
		body := twoKeysSchema +
			"type S {\n    id String primary\n    --> R (one) T\n    *-> P (one) Q\n    ! \"m\" " + read + "\n}\n" +
			qDecl
		res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_PRIMARY_KEY_TYPE: 1, schema.E_INVALID_INVARIANT: 1})
	}
}

// No key could answer Min over a collection that keeps nothing, or a numeric variable no lambda binds.
func TestLoad_AnIncompleteTypeIsStillJudgedByItsFacts(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body  string
		cause diagnostic.Code
	}{
		"a filter that keeps nothing of an unsettled key": {
			"type T {\n    id String primary\n    n Integer primary\n}\ntype S {\n    id String primary\n    --> R (one) T\n    ! \"k\" (R -> Filter { false } -> Min) == nil\n}\n",
			schema.E_INVALID_PRIMARY_KEY_TYPE,
		},
		"an unbound numeric variable below an unresolved supertype": {
			"type S extends Nope {\n    id String primary\n    ! \"k\" $0 + 1 == 2\n}\n",
			schema.E_UNKNOWN_TYPE,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tt.body)})
			wantCounts(t, res, map[diagnostic.Code]int{tt.cause: 1, schema.E_INVALID_INVARIANT: 1})
		})
	}
}

// A Float beside an Integer is a number, which % takes, whichever type is named first.
func TestLoad_AUnionMemberJoinsEveryDeclaration(t *testing.T) {
	t.Parallel()
	for _, kinds := range [][2]string{{"Float", "Integer"}, {"Integer", "Float"}} {
		body := "schema \"main\"\npart type A {\n    n " + kinds[0] + "\n}\npart type B {\n    n " + kinds[1] + "\n}\n" +
			"type S {\n    id String primary\n    *-> X (one) A\n    *-> Y (one) B\n    ! \"k\" (X -> Default(Y)).n % 2 == 0\n}\n"
		_, err := schema.LoadString(t.Context(), body, "main.yammm")
		assert.NoError(t, err, "%v", kinds)
	}
}

const unionLayoutEntry = `schema "app"

import "lib/item" as x

type Account {
	id String primary
	*-> LOCAL (_:one) Local
	*-> REMOTE (_:one) x.Item
	! "either" (LOCAL -> Default(REMOTE)).missing != ""
}

part type Local {
	id String primary
}
`

const unionLayoutLib = `schema "lib"

part type Item {
	id String primary
}
`

func unionLayoutMessages(t *testing.T, entryPath string) []string {
	t.Helper()
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		entryPath:        []byte(unionLayoutEntry),
		"lib/item.yammm": []byte(unionLayoutLib),
	}, entryPath, schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	var re *diagnostic.ResultError
	require.ErrorAs(t, err, &re, "load with the entry at %s: %v, want a *diagnostic.ResultError", entryPath, err)
	var messages []string
	for issue := range re.Result.Issues() {
		messages = append(messages, issue.Message())
	}
	return messages
}

func TestLoad_ClosureLayoutDoesNotMoveAUnionsMessage(t *testing.T) {
	t.Parallel()

	atRoot, inDir := unionLayoutMessages(t, "main.yammm"), unionLayoutMessages(t, "a/main.yammm")
	want := `unknown property "missing" on type "Local", one of the types the value may be (Local or x.Item), in invariant "either" on type "Account"`
	assert.Contains(t, atRoot, want)
	assert.Equal(t, inDir, atRoot, "one closure in two layouts refuses with one message list")
}

const oneNameEntry = `schema "s"

import "lib/s" as x

type Account {
	id String primary
	*-> LOCAL (_:one) T
	*-> REMOTE (_:one) x.T
	! "lr" (LOCAL -> Default(REMOTE)).foo != ""
	! "rl" (REMOTE -> Default(LOCAL)).foo != ""
}

part type T {
	id String primary
	*-> FOO (_:one) P
}

part type P {
	id String primary
}
`

const oneNameLib = `schema "s"

part type T {
	id String primary
}
`

const deepEntry = `schema "main"

import "lib/item" as x

type Account {
	id String primary
	*-> LOCAL (_:one) Local
	*-> REMOTE (_:one) x.Item
	! "own" LOCAL.missing != ""
	! "imported" REMOTE.missing != ""
	! "further" REMOTE.DEEP.missing != ""
}

part type Local {
	id String primary
}
`

func TestLoad_AnInvariantNamesATypeAsAReferenceWritesIt(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm":     []byte(deepEntry),
		"lib/item.yammm": []byte("schema \"lib\"\n\nimport \"lib/deep\" as d\n\npart type Item {\n\tid String primary\n\t*-> DEEP (_:one) d.Deep\n}\n"),
		"lib/deep.yammm": []byte(deeplibSchema),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	var re *diagnostic.ResultError
	require.ErrorAs(t, err, &re, "load: %v, want a *diagnostic.ResultError", err)
	var messages []string
	for issue := range re.Result.Issues() {
		messages = append(messages, issue.Message())
	}
	for inv, name := range map[string]string{"own": "Local", "imported": "x.Item", "further": "deeplib#Deep"} {
		want := `unknown property "missing" on type "` + name + `" in invariant "` + inv + `" on type "Account"`
		assert.Contains(t, messages, want)
	}
}

func TestLoad_EveryInvariantMessageNamesATypeAsAReferenceWritesIt(t *testing.T) {
	t.Parallel()
	const entry = `schema "main"

import "lib/item" as x

type Account {
	id String primary
	*-> LOCAL (_:one) Local
	*-> REMOTE (_:one) x.Item
	! "miscased" REMOTE.deep != nil
	! "lacking" (LOCAL -> Default(REMOTE)).extra != ""
	! "disjoint" (LOCAL -> Default(REMOTE)).name -> Upper != ""
	! "indexed" REMOTE[0] != nil
	! "indexed union" (LOCAL -> Default(REMOTE))[0] != nil
}

part type Local {
	id String primary
	extra String
	name Integer
}
`
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm":     []byte(entry),
		"lib/item.yammm": []byte("schema \"lib\"\n\nimport \"lib/deep\" as d\n\npart type Item {\n\tid String primary\n\tname String\n\t*-> DEEP (_:one) d.Deep\n}\n"),
		"lib/deep.yammm": []byte(deeplibSchema),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	var re *diagnostic.ResultError
	require.ErrorAs(t, err, &re, "load: %v, want a *diagnostic.ResultError", err)
	messages := map[string]string{}
	for issue := range re.Result.Issues() {
		for _, inv := range []string{"miscased", "lacking", "disjoint", "indexed", "indexed union"} {
			if strings.Contains(issue.Message(), `in invariant "`+inv+`"`) {
				messages[inv] = issue.Message()
			}
		}
	}
	for inv, want := range map[string][]string{
		"miscased": {`relation DEEP on type "x.Item"`},
		"lacking":  {`on type "x.Item", one of the types`, "x.Item or Local"},
		"disjoint": {"(x.Item or Local)", "disjoint kinds"},
		"indexed":  {`type "x.Item" cannot be indexed`},
		// One type is quoted, and several are listed unquoted.
		"indexed union": {"the types the value may be (x.Item or Local) cannot be indexed"},
	} {
		for _, w := range want {
			assert.Contains(t, messages[inv], w, inv)
		}
	}
}

// A relation is read by its UPPER_SNAKE name, so SELF is a member and self the instance.
func TestLoad_ARelationNamedSelfLoads(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, relation string }{
		{"association", `--> SELF (_) Other`},
		{"composition", `*-> SELF (_) Part`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := `schema "self_rel"

type Other {
	id String primary
}

part type Part {
	id String primary
}

type Row {
	id String primary
	` + tc.relation + `

	! "reads both" SELF == nil || $SELF != nil && self.id != ""
}
`
			_, err := schema.LoadString(t.Context(), src, "self_rel.yammm")
			assert.NoError(t, err, "a relation named SELF was refused")
		})
	}
}
