// Package hover renders Markdown hover content for yammm schema symbols.
package hover

import (
	"fmt"
	"go/doc/comment"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/internal/doccomment"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/symbols"
)

// RenderSymbol returns Markdown hover content for sym, or "" for a symbol other than the schema that the load
// gave no data. A type's hover names source as the place it is declared, and no place when source is "".
func RenderSymbol(sym *symbols.Symbol, source string) string {
	if sym.Kind == symbols.SymbolSchema {
		return "**schema** " + codeSpan(sym.Name) + "\n"
	}
	switch data := sym.Data.(type) {
	case schema.Import:
		return renderImport(data)
	case schema.Type:
		return renderType(data, source)
	case schema.DataType:
		return renderDataType(sym.Name, data)
	case schema.Property:
		return renderProperty(qualified(sym), data)
	case schema.Relation:
		return renderRelation(qualified(sym), data)
	case schema.Invariant:
		return renderInvariant(data)
	}
	return ""
}

func renderImport(imp schema.Import) string {
	var b strings.Builder
	b.WriteString("**import** ")
	b.WriteString(codeSpan(imp.Path()))
	b.WriteString(" as ")
	b.WriteString(codeSpan(imp.Alias()))
	b.WriteString("\n")
	b.WriteString("\n")
	b.WriteString("Resolved to: ")
	b.WriteString(codeSpan(imp.ResolvedSourceID().String()))

	return b.String()
}

func renderType(t schema.Type, source string) string {
	var b strings.Builder

	b.WriteString("**")
	if k := t.Kind(); k != schema.TypeConcrete {
		b.WriteString(k.String() + " ")
	}
	b.WriteString("type** ")
	b.WriteString(codeSpan(t.Name()))

	inherits := slices.Collect(t.Inherits())
	if len(inherits) > 0 {
		b.WriteString(" extends ")
		for i, ref := range inherits {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(codeSpan(ref.String()))
		}
	}
	b.WriteString("\n")

	if doc := t.Documentation(); doc != "" {
		b.WriteString("\n")
		b.WriteString(docMarkdown(doc))
	}

	propCount := len(slices.Collect(t.Properties()))
	assocCount := len(slices.Collect(t.Associations()))
	compCount := len(slices.Collect(t.Compositions()))

	b.WriteString("\n---\n\n")

	if propCount > 0 {
		fmt.Fprintf(&b, "- Properties: %d\n", propCount)
	}
	if assocCount > 0 {
		fmt.Fprintf(&b, "- Associations: %d\n", assocCount)
	}
	if compCount > 0 {
		fmt.Fprintf(&b, "- Compositions: %d\n", compCount)
	}

	if source != "" {
		fmt.Fprintf(&b, "- Source: %s\n", codeSpan(source))
	}

	return b.String()
}

func renderDataType(name string, dt schema.DataType) string {
	var b strings.Builder
	b.WriteString("**datatype** ")
	b.WriteString(codeSpan(name))
	b.WriteString(" = ")
	b.WriteString(codeSpan(dt.Constraint().String()))
	b.WriteString("\n")

	if doc := dt.Documentation(); doc != "" {
		b.WriteString("\n")
		b.WriteString(docMarkdown(doc))
	}

	return b.String()
}

func renderProperty(name string, p schema.Property) string {
	var b strings.Builder

	b.WriteString("**property** ")
	b.WriteString(codeSpan(name))
	b.WriteString("\n\n")

	if c := p.Constraint(); c != nil {
		b.WriteString("- Type: ")
		b.WriteString(codeSpan(c.String()))
		b.WriteString("\n")
	}

	// A primary key is required, and the grammar takes one modifier.
	switch {
	case p.IsPrimaryKey():
		b.WriteString("- Modifier: primary\n")
	case p.IsRequired():
		b.WriteString("- Modifier: required\n")
	}

	if doc := p.Documentation(); doc != "" {
		b.WriteString("\n")
		b.WriteString(docMarkdown(doc))
	}

	return b.String()
}

func renderRelation(name string, r schema.Relation) string {
	var b strings.Builder

	kind := "association"
	arrow := "-->"
	if r.Kind() == schema.RelationComposition {
		kind = "composition"
		arrow = "*->"
	}

	b.WriteString("**")
	b.WriteString(kind)
	b.WriteString("** ")
	b.WriteString(codeSpan(name))
	b.WriteString("\n\n")

	mult := parse.Multiplicity(r.IsOptional(), r.IsMany())

	b.WriteString("```yammm\n")
	b.WriteString(arrow)
	b.WriteString(" ")
	b.WriteString(r.Name())
	b.WriteString(" (")
	b.WriteString(mult)
	b.WriteString(") ")
	b.WriteString(r.Target().String())
	b.WriteString("\n```\n\n")

	b.WriteString("- Target: ")
	b.WriteString(codeSpan(r.Target().String()))
	b.WriteString("\n")
	b.WriteString("- Multiplicity: ")
	b.WriteString(mult)
	b.WriteString("\n")

	if r.IsOptional() {
		b.WriteString("- Optional\n")
	}

	if doc := r.Documentation(); doc != "" {
		b.WriteString("\n")
		b.WriteString(docMarkdown(doc))
	}

	return b.String()
}

func renderInvariant(inv schema.Invariant) string {
	var b strings.Builder

	b.WriteString("**invariant** ")
	b.WriteString(codeSpan(inv.Name()))
	b.WriteString("\n\n")

	decl := "! " + parse.Quote(inv.Name()) + " " + inv.Expression()
	fence := codeFence(decl)
	b.WriteString(fence + "yammm\n")
	b.WriteString(decl)
	b.WriteString("\n" + fence + "\n")

	if doc := inv.Documentation(); doc != "" {
		b.WriteString("\n")
		b.WriteString(docMarkdown(doc))
	}

	return b.String()
}

// docMarkdown writes a doc comment, a Go doc comment, as Markdown. A hover resolves no doc link, so bracketed
// text reads literally, and an editor drops raw HTML, so every escape is a backslash.
func docMarkdown(doc string) string {
	printer := comment.Printer{HeadingID: func(*comment.Heading) string { return "" }}
	return doccomment.Markdown(&printer, doccomment.Parse(doc, nil), doccomment.Backslash)
}

// relativeSourcePath returns sourceID's path under moduleRoot as "./" and a slash-separated path, or the
// identity when there is no root or it lies outside it. The root is compared as an identity, so a root spelled
// in another Unicode form or through a link still holds its files.
func relativeSourcePath(sourceID location.SourceID, moduleRoot string) string {
	root, err := location.SourceIDFromPath(moduleRoot)
	if err != nil {
		return sourceID.String()
	}
	rel, ok := sourceID.Rel(root)
	if !ok || strings.HasPrefix(rel, "../") {
		return sourceID.String()
	}
	return "./" + rel
}

// codeFence returns a fence that no backtick run in body can close.
func codeFence(body string) string {
	return strings.Repeat("`", max(3, longestBacktickRun(body)+1))
}

// spanLineBreaks writes a line break as its escape, so a code span stays on one line and opens no block.
var spanLineBreaks = strings.NewReplacer("\r", `\r`, "\n", `\n`)

// codeSpan writes text as one CommonMark code span on one line. CommonMark strips one space from each side of
// some spans, so a space is added where text would lose its own or where a backtick would join the fence.
func codeSpan(text string) string {
	text = spanLineBreaks.Replace(text)
	fence := strings.Repeat("`", longestBacktickRun(text)+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") ||
		(strings.HasPrefix(text, " ") && strings.HasSuffix(text, " ") && strings.TrimLeft(text, " ") != "") {
		text = " " + text + " "
	}
	return fence + text + fence
}

func longestBacktickRun(s string) int {
	longest, run := 0, 0
	for i := range len(s) {
		if s[i] == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

// qualified returns sym's name after the names of the types and relations that enclose it.
func qualified(sym *symbols.Symbol) string {
	name := sym.Name
	for p := sym.Parent; p != nil && p.Kind != symbols.SymbolSchema; p = p.Parent {
		name = p.Name + "." + name
	}
	return name
}
