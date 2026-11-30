package format

import (
	"strings"
	"testing"
)

// listForm is one declaration whose list phase 3 lays out, as a source around
// a list holding one item of n bytes: on one line, with or without a trailing
// comma, or wrapped one item a line.
type listForm struct {
	name     string
	single   func(item string, comma bool) string
	wrapped  func(item string) string
	enclosed func(lines string) string
}

var listForms = []listForm{
	{
		name:     "property Enum",
		single:   func(v string, comma bool) string { return "\tc Enum[\"" + v + "\"" + trailing(comma) + "] required\n" },
		wrapped:  func(v string) string { return "\tc Enum[\n\t\t\"" + v + "\",\n\t] required\n" },
		enclosed: func(lines string) string { return typeHead + lines + "}\n" },
	},
	{
		name:   "edge property Enum",
		single: func(v string, comma bool) string { return "\t\tc Enum[\"" + v + "\"" + trailing(comma) + "]\n" },
		wrapped: func(v string) string {
			return "\t\tc Enum[\n\t\t\t\"" + v + "\",\n\t\t]\n"
		},
		enclosed: func(lines string) string {
			return typeHead + "\t--> R (one) T {\n" + lines + "\t}\n}\n"
		},
	},
	{
		name:     "data type Enum",
		single:   func(v string, comma bool) string { return "type K = Enum[\"" + v + "\"" + trailing(comma) + "]\n" },
		wrapped:  func(v string) string { return "type K = Enum[\n\t\"" + v + "\",\n]\n" },
		enclosed: func(lines string) string { return fileHead + lines },
	},
	{
		name: "extends clause",
		single: func(v string, comma bool) string {
			return "type C extends A, B" + v + trailing(comma) + " {\n"
		},
		wrapped:  func(v string) string { return "type C extends\n\tA,\n\tB" + v + ",\n{\n" },
		enclosed: func(lines string) string { return fileHead + lines + "}\n" },
	},
}

// joinedWidth is the width of a one-line form's line.
func joinedWidth(single string) int { return displayWidth(strings.TrimSuffix(single, "\n")) }

func trailing(comma bool) string {
	if comma {
		return ","
	}
	return ""
}

// TestSource_LaysOutAListByItsJoinedWidth pins the one rule phase 3 lays an
// Enum type or an extends clause out by, for each declaration that holds one:
// the list is on one line when that line, the values or parents joined without
// a trailing comma, fits 100 cells, and is wrapped one item a line otherwise.
// Every form of a list is laid out alike, so the output is a fixed point.
func TestSource_LaysOutAListByItsJoinedWidth(t *testing.T) {
	t.Parallel()

	for _, form := range listForms {
		for _, width := range []int{lineWidthThreshold, lineWidthThreshold + 1} {
			item := strings.Repeat("x", width-joinedWidth(form.single("", false)))
			want := form.enclosed(form.wrapped(item))
			if width <= lineWidthThreshold {
				want = form.enclosed(form.single(item, false))
			}
			if got := joinedWidth(form.single(item, false)); got != width {
				t.Fatalf("%s: the joined line is %d cells, the case is %d", form.name, got, width)
			}
			for _, in := range []struct{ shape, src string }{
				{"one line", form.enclosed(form.single(item, false))},
				{"one line with a trailing comma", form.enclosed(form.single(item, true))},
				{"wrapped", form.enclosed(form.wrapped(item))},
			} {
				got, err := formatText(in.src)
				if err != nil {
					t.Fatalf("%s at %d cells, %s: Source: %v", form.name, width, in.shape, err)
				}
				if got != want {
					t.Errorf("%s at %d cells, %s:\n got %q\nwant %q", form.name, width, in.shape, got, want)
				}
			}
		}
	}
}

// TestLexicalLines_IndentsAWrappedListAsPhaseThreeWritesIt pins that phases 1
// and 3 agree on a wrapped list's lines: each declaration's list written one
// item a line passes phase 1 unchanged, and phase 3 then changes nothing, so a
// formatted file takes no second parse. A list of another constraint keeps the
// line its author gave it.
func TestLexicalLines_IndentsAWrappedListAsPhaseThreeWritesIt(t *testing.T) {
	t.Parallel()

	parents := fileHead + "type A {\n\tid String primary\n}\n\ntype B {\n\tid String primary\n}\n\n"
	sources := []string{
		fileHead + "type T {\n\tid String primary\n\tcode String[\n\t1,\n\t100\n\t]\n}\n",
		fileHead + "type T {\n\tid String primary\n\tcode String[ // c\n\t1,\n\t100\n\t]\n}\n",
		typeHead + "\tid String primary\n\tc Enum[\n\t\t\"a\",\n\t\t// c\n\t\t\"b\",\n\t]\n}\n",
		typeHead + "\tid String primary\n\tc // c\n\tEnum[\"a\", \"b\"]\n}\n",
		parents + "type C extends\n\t// c\n\tA,\n\tB,\n{\n\tid String primary\n}\n",
		parents + "type C extends\n\n\tA, B\n{ // c\n\tid String primary\n}\n",
		parents + "type C extends A,\n\tB\n\n{ // c\n\tid String primary\n}\n",
	}
	for _, form := range listForms {
		item := strings.Repeat("x", lineWidthThreshold+1-joinedWidth(form.single("", false)))
		sources = append(sources, form.enclosed(form.wrapped(item)))
	}
	for _, src := range sources {
		ls, _, err := lexicalLines(src)
		if err != nil {
			t.Fatalf("lexicalLines(%q): %v", src, err)
		}
		if got := joinLines(ls); got != src {
			t.Errorf("phase 1 moved a formatted list:\n got %q\nwant %q", got, src)
		}
		if got := joinLines(wrapLongLines(ls)); got != src {
			t.Errorf("phase 3 moved phase 1's list:\n got %q\nwant %q", got, src)
		}
	}
}

// TestSource_LaysOutAnEnumOnALaterLineThanItsDeclaration pins that an Enum type
// whose "Enum" stands on a later line than its declaration's first token, after
// a line comment, is laid out by its joined width as any other.
func TestSource_LaysOutAnEnumOnALaterLineThanItsDeclaration(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("v", lineWidthThreshold)
	for _, tt := range []struct{ name, in, want string }{
		{
			"a property's long Enum wraps",
			typeHead + "\tid String primary\n\tc // c\n\t\tEnum[\"" + long + "\", \"b\"]\n}\n",
			typeHead + "\tid String primary\n\tc // c\n\tEnum[\n\t\t\"" + long + "\",\n\t\t\"b\",\n\t]\n}\n",
		},
		{
			"a property's wrapped Enum that fits folds",
			typeHead + "\tid String primary\n\tc // c\n\tEnum[\n\t\t\"a\",\n\t\t\"b\",\n\t]\n}\n",
			typeHead + "\tid String primary\n\tc // c\n\tEnum[\"a\", \"b\"]\n}\n",
		},
		{
			"a data type's long Enum wraps",
			fileHead + "type C = // c\nEnum[\"" + long + "\", \"b\"]\n",
			fileHead + "type C = // c\nEnum[\n\t\"" + long + "\",\n\t\"b\",\n]\n",
		},
		{
			"a data type's wrapped Enum that fits folds",
			fileHead + "type C = // c\nEnum[\n\t\"a\",\n\t\"b\",\n]\n",
			fileHead + "type C = // c\nEnum[\"a\", \"b\"]\n",
		},
	} {
		got, err := Source([]byte(tt.in))
		if err != nil {
			t.Fatalf("%s: Source: %v", tt.name, err)
		}
		if string(got) != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
		if again, err := Source(got); err != nil || string(again) != string(got) {
			t.Errorf("%s: a second pass gives %q, %v", tt.name, again, err)
		}
	}
}

// TestSource_WritesAListOnTheLineOfItsKeyword pins that "Enum" and its "[", and
// a type's head through "extends", stand on one line, so phase 3 lays out the
// list they open; a comment between them keeps its line, and an Enum's values
// stand one level deeper after it too.
func TestSource_WritesAListOnTheLineOfItsKeyword(t *testing.T) {
	t.Parallel()

	parent := fileHead + "abstract type A {\n\tid String primary\n}\n\nabstract type B {\n\tnm String\n}\n\n"
	for _, tt := range []struct{ name, in, want string }{
		{
			"an Enum's bracket on the next line",
			typeHead + "\tid String primary\n\tc Enum\n\t[\"a\", \"b\"]\n}\n",
			typeHead + "\tid String primary\n\tc  Enum[\"a\", \"b\"]\n}\n",
		},
		{
			"an Enum's bracket after a blank line",
			typeHead + "\tid String primary\n\tc Enum\n\n\t[\n\t\"a\",\n\t\"b\"]\n}\n",
			typeHead + "\tid String primary\n\tc  Enum[\"a\", \"b\"]\n}\n",
		},
		{
			"a comment between an Enum and its bracket",
			typeHead + "\tid String primary\n\tc Enum // c\n\t[\n\t\"a\",\n\t\"b\"\n\t]\n}\n",
			typeHead + "\tid String primary\n\tc  Enum           // c\n\t[\n\t\t\"a\",\n\t\t\"b\"\n\t]\n}\n",
		},
		{
			"extends on the line after the name",
			parent + "type C\nextends A, B {\n\tid String primary\n}\n",
			parent + "type C extends A, B {\n\tid String primary\n}\n",
		},
		{
			"extends and each parent on a line of its own",
			parent + "type C\nextends\n\tA,\n\tB {\n\tid String primary\n}\n",
			parent + "type C extends A, B {\n\tid String primary\n}\n",
		},
		{
			"a head written a word a line",
			parent + "type\nC\nextends\nA,\nB {\n\tid String primary\n}\n",
			parent + "type C extends A, B {\n\tid String primary\n}\n",
		},
		{
			"an abstract head over two lines with a long extends",
			parent + "abstract\ntype C\nextends " + strings.Repeat("A, B, ", 20) + "A, B {\n\tid String primary\n}\n",
			parent + "abstract type C extends\n" + strings.Repeat("\tA,\n\tB,\n", 21) + "{\n\tid String primary\n}\n",
		},
		{
			"a head with no extends over two lines",
			parent + "abstract\ntype C {\n\tid String primary\n}\n",
			parent + "abstract type C {\n\tid String primary\n}\n",
		},
		{
			"a comment inside a head",
			parent + "abstract // c\ntype C extends A {\n\tid String primary\n}\n",
			parent + "abstract // c\ntype C extends A {\n\tid String primary\n}\n",
		},
		{
			"a comment inside a head over an extends clause written over lines",
			parent + "abstract // c\ntype C extends\nA,\nB {\n\tid String primary\n}\n",
			parent + "abstract // c\ntype C extends A, B {\n\tid String primary\n}\n",
		},
		{
			"a comment inside a head over a long extends clause",
			parent + "abstract // c\ntype C extends " + strings.Repeat("A, B, ", 20) + "A, B {\n\tid String primary\n}\n",
			parent + "abstract // c\ntype C extends\n" + strings.Repeat("\tA,\n\tB,\n", 21) + "{\n\tid String primary\n}\n",
		},
		{
			"a qualified parent written over two lines at its dot",
			"schema \"s\"\n\nimport \"./p\" as p\n\ntype C extends p\n.A, B {\n\tid String primary\n}\n",
			"schema \"s\"\n\nimport \"./p\" as p\n\ntype C extends p.A, B {\n\tid String primary\n}\n",
		},
		{
			"a qualified parent written over two lines at its dot after a comment inside a head",
			"schema \"s\"\n\nimport \"./p\" as p\n\ntype C // c\nextends p.\nA {\n\tid String primary\n}\n",
			"schema \"s\"\n\nimport \"./p\" as p\n\ntype C // c\nextends p.A {\n\tid String primary\n}\n",
		},
		{
			"a comment between the name and extends",
			parent + "type C // c\nextends A {\n\tid String primary\n}\n",
			parent + "type C // c\nextends A {\n\tid String primary\n}\n",
		},
	} {
		got, err := Source([]byte(tt.in))
		if err != nil {
			t.Fatalf("%s: Source: %v", tt.name, err)
		}
		if string(got) != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
		if again, err := Source(got); err != nil || string(again) != string(got) {
			t.Errorf("%s: a second pass gives %q, %v", tt.name, again, err)
		}
	}
}
