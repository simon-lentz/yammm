package doclint_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
)

// runLengthGate runs the gate over a module that holds one file, name. src
// follows a package clause unless it holds its own.
func runLengthGate(t *testing.T, name, src string) (*recorder, int) {
	t.Helper()
	if !strings.Contains(src, "package ") {
		src = "package m\n\n" + src
	}
	root := t.TempDir()
	for file, text := range map[string]string{"go.mod": "module example.com/m\n", name: src} {
		path := filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := &recorder{}
	return r, doclint.AssertCommentLengths(r, root)
}

func TestAssertCommentLengths(t *testing.T) {
	t.Parallel()
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) }
	for name, tc := range map[string]struct {
		file string // m.go when empty
		src  string
		want string // a fragment of the one report, or empty for none
	}{
		"exported at four":            {src: "// F a. B. C. D.\nfunc F() {}\n"},
		"exported at five":            {src: "// F a. B. C. D. E.\nfunc F() {}\n", want: "m.go:3:1: the doc comment of F is 5 sentences and 6 words; the limit is 4 sentences and 100 words"},
		"unexported at two":           {src: "// f a. B.\nfunc f() {}\n"},
		"unexported at three":         {src: "// f a. B. C.\nfunc f() {}\n", want: "the doc comment of f is 3 sentences and 4 words; the limit is 2 sentences and 50 words"},
		"one sentence at fifty words": {src: "// " + words(50) + "\nfunc f() {}\n"},
		"one sentence past fifty":     {src: "// " + words(51) + "\nfunc f() {}\n", want: "is 1 sentences and 51 words"},
		"an exported method":          {src: "type t int\n\n// M a. B. C.\nfunc (t) M() {}\n"},
		"an exported field":           {src: "type T struct {\n\t// F a. B. C.\n\tF int\n}\n"},
		"an unexported field":         {src: "type T struct {\n\t// f a. B. C.\n\tf int\n}\n", want: "the doc comment of f is 3"},
		"an embedded field":           {src: "type e int\n\ntype T struct {\n\t// a. B. C.\n\t*e\n}\n", want: "the doc comment of e is 3"},
		"an interface method":         {src: "type T interface {\n\t// m a. B. C.\n\tm()\n}\n", want: "the doc comment of m is 3"},
		"a group with one exported":   {src: "// a. B. C.\nconst (\n\ta = 1\n\tB = 2\n)\n"},
		"a group with none":           {src: "// a. B. C.\nconst (\n\ta = 1\n\tb = 2\n)\n", want: "the doc comment of a is 3"},
		"a value in a group":          {src: "const (\n\t// a. B. C.\n\ta = 1\n)\n", want: "the doc comment of a is 3"},
		"a type in a group":           {src: "type (\n\t// a. B. C.\n\ta int\n)\n", want: "the doc comment of a is 3"},
		"a test file exports nothing": {file: "m_test.go", src: "// F a. B. C.\nfunc F() {}\n", want: "the limit is 2 sentences"},

		"two lines in a body":           {src: "func f() {\n\t// a\n\t// b\n}\n"},
		"three lines in a body":         {src: "func f() {\n\t// a\n\t// b\n\t// c\n}\n", want: "m.go:4:2: a comment is 3 lines and 3 words; the limit is 2 lines and 50 words"},
		"a blank line is not counted":   {src: "func f() {\n\t// a\n\t//\n\t// b\n}\n"},
		"two long lines in a body":      {src: "func f() {\n\t// " + words(26) + "\n\t// " + words(25) + "\n}\n", want: "a comment is 2 lines and 51 words"},
		"a declaration in a body":       {src: "func f() {\n\t// a\n\t// b\n\t// c\n\ttype T int\n}\n", want: "a comment is 3 lines"},
		"a comment on no declaration":   {src: "// a\n// b\n// c\n\nfunc f() {}\n", want: "a comment is 3 lines"},
		"a comment in a package value":  {src: "var v = []int{\n\t// a\n\t// b\n\t// c\n\t1,\n}\n", want: "a comment is 3 lines"},
		"a block comment":               {src: "func f() {\n\t/* a\n\tb\n\tc */\n}\n", want: "a comment is 3 lines"},
		"directives are not counted":    {src: "func f() {\n\t// a\n\t// b\n\t//nolint:errcheck // a reason\n\t_ = 1\n}\n"},
		"an example's output":           {file: "m_test.go", src: "func Example() {\n\t// Output:\n\t// a\n\t// b\n}\n"},
		"an example's unordered output": {file: "m_test.go", src: "func Example() {\n\t// Unordered output:\n\t// a\n\t// b\n}\n"},

		"an end inside quotes":      {src: "// f says \"a.\" B (c.) D.\nfunc f() {}\n", want: "is 3 sentences"},
		"a stop inside a word":      {src: "// f reads v1.2.3 and a.go. B.\nfunc f() {}\n"},
		"a paragraph ends one":      {src: "// f a\n//\n// b\n//\n// c\nfunc f() {}\n", want: "is 3 sentences"},
		"each list item is one":     {src: "// f a:\n//   - b\n//   - c\nfunc f() {}\n", want: "is 3 sentences"},
		"a code block is not read":  {src: "// f a:\n//\n//\tb. C. D. E.\nfunc f() {}\n"},
		"a URL is a word":           {src: "// " + words(50) + " https://go.dev\nfunc f() {}\n", want: "51 words"},
		"a doc link is a word":      {src: "// " + words(50) + " [fmt.Println]\nfunc f() {}\n", want: "51 words"},
		"a question and an outcry":  {src: "// f a? B! C.\nfunc f() {}\n", want: "is 3 sentences"},
		"a comment above an import": {src: "// a\n// b\n// c\nimport \"fmt\"\n", want: "a comment is 3 lines"},
		"a heading is a sentence":   {src: "// F a. B. C.\n//\n// # D\n//\n// E.\nfunc F() {}\n", want: "is 5 sentences"},
		"another host's file":       {file: "m_windows.go", src: "// f a. B. C.\nfunc f() {}\n", want: "m_windows.go"},
		"a file behind a build tag": {file: "x/m.go", src: "//go:build never\n\npackage m\n\n// f a. B. C.\nfunc f() {}\n", want: "x/m.go:5:1"},
		"a file under testdata":     {file: "testdata/m.go", src: "// f a. B. C.\nfunc f() {}\n"},
		"the package doc is exempt": {src: "// Package m a.\n//\n// b.\n//\n// c.\npackage m\n"},
		"a generated file":          {src: "// Code generated by g. DO NOT EDIT.\n\npackage m\n\n// f a. B. C.\nfunc f() {}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file := tc.file
			if file == "" {
				file = "m.go"
			}
			r, _ := runLengthGate(t, file, tc.src)
			if tc.want == "" {
				if len(r.msgs) != 0 {
					t.Errorf("reported %q, want nothing", r.msgs)
				}
				return
			}
			if len(r.msgs) != 1 || !strings.Contains(filepath.ToSlash(r.msgs[0]), tc.want) {
				t.Errorf("reported %q, want one report that holds %q", r.msgs, tc.want)
			}
		})
	}
}

func TestAssertCommentLengths_ReportsWhatItCannotRead(t *testing.T) {
	t.Parallel()
	r, checked := runLengthGate(t, "m.go", "package")
	if checked != 0 || !r.reports("m.go") {
		t.Errorf("a file that does not parse: checked %d, reported %q", checked, r.msgs)
	}
	r = &recorder{}
	if checked := doclint.AssertCommentLengths(r, "testdata/does-not-exist"); checked != 0 || len(r.msgs) != 1 {
		t.Errorf("a missing root: checked %d, reported %q", checked, r.msgs)
	}
}

func TestAssertCommentLengths_CountsWhatItRead(t *testing.T) {
	t.Parallel()
	src := "// f a.\nfunc f() {\n\t// b\n\t//nolint:errcheck // a reason\n\t_ = 1 //nolint:gosec // a reason\n}\n"
	if _, checked := runLengthGate(t, "m.go", src); checked != 2 {
		t.Errorf("checked %d comments, want the doc and the one that holds text", checked)
	}
}
