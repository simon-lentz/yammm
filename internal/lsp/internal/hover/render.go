// Package hover renders Markdown hover content for yammm schema symbols.
package hover

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
)

// RenderSymbol generates Markdown hover content for the given symbol. A type's
// hover names source as the place it is declared, and no place when source is
// "". Returns empty string if the symbol kind is unknown or has no renderable data.
func RenderSymbol(sym *symbols.Symbol, source string) string {
	switch sym.Kind {
	case symbols.SymbolSchema:
		return renderSchema(sym)
	case symbols.SymbolImport:
		return renderImport(sym)
	case symbols.SymbolType:
		return renderType(sym, source)
	case symbols.SymbolDataType:
		return renderDataType(sym)
	case symbols.SymbolProperty:
		return renderProperty(sym)
	case symbols.SymbolAssociation, symbols.SymbolComposition:
		return renderRelation(sym)
	case symbols.SymbolInvariant:
		return renderInvariant(sym)
	default:
		return ""
	}
}

// renderSchema generates hover content for a schema symbol.
func renderSchema(sym *symbols.Symbol) string {
	var b strings.Builder
	b.WriteString("**schema** ")
	b.WriteString(codeSpan(sym.Name))
	b.WriteString("\n")
	return b.String()
}

// renderImport generates hover content for an import symbol.
func renderImport(sym *symbols.Symbol) string {
	imp, ok := sym.Data.(schema.Import)
	if !ok {
		return ""
	}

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

// renderType generates hover content for a type symbol.
func renderType(sym *symbols.Symbol, source string) string {
	t, ok := sym.Data.(schema.Type)
	if !ok {
		return ""
	}

	var b strings.Builder

	// Type header with modifiers
	b.WriteString("**")
	if t.IsAbstract() {
		b.WriteString("abstract ")
	}
	if t.IsPart() {
		b.WriteString("part ")
	}
	b.WriteString("type** ")
	b.WriteString(codeSpan(t.Name()))

	// Inheritance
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

	// Documentation: embedded as-is, allowing markdown formatting in comments.
	// DSL block comments (/* ... */) may contain markdown for rich hover display.
	if doc := t.Documentation(); doc != "" {
		b.WriteString("\n")
		b.WriteString(doc)
		b.WriteString("\n")
	}

	// Summary counts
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

	// Source location
	if source != "" {
		fmt.Fprintf(&b, "- Source: %s\n", codeSpan(source))
	}

	return b.String()
}

// renderDataType generates hover content for a datatype symbol.
func renderDataType(sym *symbols.Symbol) string {
	dt, ok := sym.Data.(schema.DataType)
	if !ok {
		return ""
	}

	var b strings.Builder
	b.WriteString("**datatype** ")
	b.WriteString(codeSpan(sym.Name))
	b.WriteString(" = ")
	b.WriteString(codeSpan(dt.Constraint().String()))
	b.WriteString("\n")

	if doc := dt.Documentation(); doc != "" {
		b.WriteString("\n")
		b.WriteString(doc)
		b.WriteString("\n")
	}

	return b.String()
}

// renderProperty generates hover content for a property symbol.
func renderProperty(sym *symbols.Symbol) string {
	p, ok := sym.Data.(schema.Property)
	if !ok {
		return ""
	}

	var b strings.Builder

	// Property header with owner
	b.WriteString("**property** ")
	b.WriteString(codeSpan(qualified(sym.ParentName, p.Name())))
	b.WriteString("\n\n")

	// Type/constraint
	if c := p.Constraint(); c != nil {
		b.WriteString("- Type: ")
		b.WriteString(codeSpan(c.String()))
		b.WriteString("\n")
	}

	// Modifiers: only show actual DSL keywords (primary, required).
	// Optional is the default state, not a keyword—omit it to avoid confusion.
	var modifiers []string
	if p.IsPrimaryKey() {
		modifiers = append(modifiers, "primary")
	}
	if p.IsRequired() {
		modifiers = append(modifiers, "required")
	}
	if len(modifiers) > 0 {
		b.WriteString("- Modifiers: ")
		b.WriteString(strings.Join(modifiers, ", "))
		b.WriteString("\n")
	}

	// Documentation
	if doc := p.Documentation(); doc != "" {
		b.WriteString("\n")
		b.WriteString(doc)
		b.WriteString("\n")
	}

	return b.String()
}

// renderRelation generates hover content for a relation symbol.
func renderRelation(sym *symbols.Symbol) string {
	r, ok := sym.Data.(schema.Relation)
	if !ok {
		return ""
	}

	var b strings.Builder

	// Relation header
	kind := "association"
	arrow := "-->"
	if r.IsComposition() {
		kind = "composition"
		arrow = "*->"
	}

	b.WriteString("**")
	b.WriteString(kind)
	b.WriteString("** ")
	b.WriteString(codeSpan(qualified(sym.ParentName, r.Name())))
	b.WriteString("\n\n")

	// Target and multiplicity
	mult := "one"
	if r.IsMany() {
		mult = "many"
	}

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

	// Documentation
	if doc := r.Documentation(); doc != "" {
		b.WriteString("\n")
		b.WriteString(doc)
		b.WriteString("\n")
	}

	return b.String()
}

// renderInvariant generates hover content for an invariant symbol.
func renderInvariant(sym *symbols.Symbol) string {
	inv, ok := sym.Data.(schema.Invariant)
	if !ok {
		return ""
	}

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
		b.WriteString(doc)
		b.WriteString("\n")
	}

	return b.String()
}

// relativeSourcePath returns a relative path for display in hover.
// Paths are normalized to forward slashes for consistent cross-platform display.
func relativeSourcePath(sourceID location.SourceID, moduleRoot string) string {
	if moduleRoot == "" {
		return sourceID.String()
	}

	// SourceID.String() always uses forward slashes.
	// moduleRoot uses OS-native separators. Normalize both to OS-native
	// for filepath.Rel, then convert result to forward slashes for display.
	path := filepath.FromSlash(sourceID.String())
	root := filepath.FromSlash(moduleRoot)

	rel, err := filepath.Rel(root, path)
	if err != nil {
		return sourceID.String()
	}

	if strings.HasPrefix(rel, "..") {
		return sourceID.String()
	}

	// Use forward slashes for consistent display across platforms
	return "./" + filepath.ToSlash(rel)
}

// codeFence returns a backtick fence longer than every backtick run in body,
// so a string literal holding backticks cannot close the block.
func codeFence(body string) string {
	return strings.Repeat("`", max(3, longestBacktickRun(body)+1))
}

// spanLineBreaks writes a line break as its escape, so a code span stays on
// one line and opens no block.
var spanLineBreaks = strings.NewReplacer("\r", `\r`, "\n", `\n`)

// codeSpan writes text as one CommonMark code span on one line. A line break
// shows as its escape, so text holding one and text holding the escape show
// alike. Its backtick run is one longer than every run in text. One space pads
// each side when text begins or ends with a backtick, or begins and ends with a
// space without being spaces alone, since CommonMark strips one such pair.
// Empty text gives two backticks, which CommonMark reads as text.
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

// qualified returns name, preceded by its owner and a dot when it has one.
func qualified(owner, name string) string {
	if owner == "" {
		return name
	}
	return owner + "." + name
}
