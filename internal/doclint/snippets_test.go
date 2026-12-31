package doclint_test

import (
	"maps"
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func fence(code string) string { return "```go\n" + code + "\n```\n" }

func TestAssertSnippetsCompile(t *testing.T) {
	for _, tt := range []struct {
		name  string
		files map[string]string
		rules doclint.SnippetRules
		count doclint.SnippetCount
		want  []string
	}{
		{
			name:  "a file",
			files: map[string]string{"a.md": fence("package main\n\nimport \"m/gadget\"\n\nfunc main() { _, _ = gadget.New(1) }")},
			count: doclint.SnippetCount{Fences: 1},
		},
		{
			name:  "declarations with their own import",
			files: map[string]string{"a.md": fence("import \"m/gadget\"\n\nfunc f() gadget.Gadget { return gadget.Gadget{} }")},
			count: doclint.SnippetCount{Fences: 1},
		},
		{
			name:  "statements, whose last variable is unused",
			files: map[string]string{"a.md": fence("g, err := gadget.New(1)\nif err != nil {\n\treturn err\n}")},
			count: doclint.SnippetCount{Fences: 1},
		},
		{
			name:  "the rules' names, one of which needs another and an import",
			files: map[string]string{"a.md": fence("err := errors.New(name(all))")},
			rules: doclint.SnippetRules{
				Imports: []string{"errors"},
				Decls:   "var all gadgets\ntype gadgets []gadget.Gadget\nfunc name(gadgets) string { return \"\" }",
			},
			count: doclint.SnippetCount{Fences: 1},
		},
		{
			name:  "each fault, at its own line",
			files: map[string]string{"a.md": "# A\n\n" + fence("g, _ := gadget.New(1)\n_ = g.Weight\n_, _ = gadget.New(\"1\")") + fence("_ = missing")},
			count: doclint.SnippetCount{Fences: 2},
			want: []string{
				"a.md:5: the Go snippet does not compile: g.Weight undefined (type gadget.Gadget has no field or method Weight)",
				"a.md:6: the Go snippet does not compile: cannot use \"1\" (untyped string constant) as int value in argument to gadget.New",
				"a.md:9: the Go snippet does not compile: undefined: missing",
			},
		},
		{
			name:  "an import the snippet does not use",
			files: map[string]string{"a.md": fence("import \"m/gadget\"\n\nvar x int")},
			count: doclint.SnippetCount{Fences: 1},
			want:  []string{"a.md:2: the Go snippet does not compile: \"m/gadget\" imported and not used"},
		},
		{
			name: "imports that do not build or exist, beside another fault",
			files: map[string]string{
				"a.md":             fence("_ = broken.X") + fence("import \"m/missing\"\n\nvar x = missing.X") + fence("_, _ = gadget.New(\"1\")"),
				"broken/broken.go": "package broken\n\nvar X int = \"\"\n",
			},
			count: doclint.SnippetCount{Fences: 3},
			want: []string{
				"a.md:2: the Go snippet does not compile: could not import m/broken (go list finds no package that builds)",
				"a.md:5: the Go snippet does not compile: could not import m/missing (go list finds no package that builds)",
				"a.md:10: the Go snippet does not compile: cannot use \"1\" (untyped string constant) as int value in argument to gadget.New",
			},
		},
		{
			name:  "a fence that does not parse",
			files: map[string]string{"a.md": fence("for { ... }")},
			count: doclint.SnippetCount{Fences: 1},
			want:  []string{"the go fence does not parse: a.md:2: expected statement, found '...' (and 1 more errors)"},
		},
		{
			name:  "a fence of another language and one under testdata",
			files: map[string]string{"a.md": "```\n_ = missing\n```\n", "testdata/b.md": fence("_ = missing")},
		},
		{
			name:  "names of the rules that no snippet uses",
			files: map[string]string{"a.md": fence("var x int")},
			rules: doclint.SnippetRules{Imports: []string{"log/slog"}, Decls: "var g gadget.Gadget"},
			count: doclint.SnippetCount{Fences: 1},
			want: []string{
				"the snippet rules state g, which no snippet uses",
				"the snippet rules state slog, which no snippet uses",
			},
		},
		{
			name:  "a name the snippet declares itself",
			files: map[string]string{"a.md": fence("g := 1\n_ = g + 1")},
			rules: doclint.SnippetRules{Decls: "var g gadget.Gadget"},
			count: doclint.SnippetCount{Fences: 1},
			want:  []string{"the snippet rules state g, which no snippet uses"},
		},
		{
			name:  "a fault in the rules, at the line of the snippet that uses it",
			files: map[string]string{"a.md": fence("_ = g")},
			rules: doclint.SnippetRules{Decls: "var g gadget.Missing"},
			count: doclint.SnippetCount{Fences: 1},
			want:  []string{"a.md:2: the Go snippet does not compile: undefined: gadget.Missing"},
		},
		{
			name: "the docs that go doc shows",
			files: map[string]string{
				"shown/shown.go": "// Package shown is a fixture:\n//\n//\t_ = missing1\n//\n// A layout is no Go:\n//\n//\ta -> b\npackage shown\n\n" +
					"// T is a type:\n//\n//\tvar ok int\n//\n// and again:\n//\n//\tvar t shown.T\n//\t_ = t.missing2\ntype T struct {\n" +
					"\t// F is a field:\n\t//\n\t//\t_ = missing3\n\tF int\n\t// f is not shown:\n\t//\n\t//\t_ = hidden\n\tf int\n}\n\n" +
					"// u is not shown:\n//\n//\t_ = hidden\ntype u struct{}\n\n" +
					"// M is not shown:\n//\n//\t_ = hidden\nfunc (u) M() {}\n",
				"shown/shown_test.go": "package shown\n\n// X is not shown:\n//\n//\t_ = hidden\ntype X int\n",
				"internal/in/in.go":   "// Package in is internal:\n//\n//\t_ = hidden\npackage in\n",
			},
			count: doclint.SnippetCount{DocBlocks: 4},
			want: []string{
				"shown/shown.go:3: the Go snippet does not compile: undefined: missing1",
				"shown/shown.go:17: the Go snippet does not compile: t.missing2 undefined (type shown.T has no field or method missing2)",
				"shown/shown.go:21: the Go snippet does not compile: undefined: missing3",
			},
		},
		{
			name:  "rules that do not parse",
			rules: doclint.SnippetRules{Decls: "var"},
			want:  []string{"reading the snippet rules: parsing the declarations: 2:4: expected 'IDENT', found 'EOF'"},
		},
		{
			name:  "a declaration of two names",
			rules: doclint.SnippetRules{Decls: "var a, b int"},
			want:  []string{"reading the snippet rules: one declaration declares [\"a\" \"b\"], want one name"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"gadget/gadget.go": gadgetPackage}
			maps.Copy(files, tt.files)
			r := &recorder{}
			count := doclint.AssertSnippetsCompile(r, writeModule(t, files), tt.rules)
			yammmtest.Diff(t, tt.count, count)
			yammmtest.Diff(t, tt.want, r.msgs)
		})
	}
}
