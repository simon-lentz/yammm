package mapping

import (
	"fmt"
	"iter"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// InvalidIdentifier is the code [Labels.CheckIdentifiers] raises. schema/cypher exports it as
// E_NEO4J_INVALID_IDENTIFIER.
var InvalidIdentifier = diag.NewCode("E_NEO4J_INVALID_IDENTIFIER")

// Labels composes node labels: Prefix + schema name + Separator + type name. An empty Separator means
// [DefaultSeparator]. [Labels.CheckIdentifiers] judges the rule a label must keep.
type Labels struct {
	Prefix    string
	Separator string
}

// DefaultSeparator is the separator an empty [Labels.Separator] stands for.
const DefaultSeparator = "__"

func (l Labels) separator() string {
	if l.Separator == "" {
		return DefaultSeparator
	}
	return l.Separator
}

// Label returns t's node label under the name of the schema that declares t. It does not judge the label.
func (l Labels) Label(t schema.Type) string {
	return l.Prefix + t.SchemaName() + l.separator() + t.Name()
}

// LabeledTypes yields each type of [Types] with its label, without judging the label.
func (l Labels) LabeledTypes(s schema.Schema) iter.Seq2[schema.Type, string] {
	return func(yield func(schema.Type, string) bool) {
		for t := range Types(s) {
			if !yield(t, l.Label(t)) {
				return
			}
		}
	}
}

// CheckIdentifiers judges the names s's import closure stores by the package doc's Identifier Rule, and
// returns the breaks as one *[diag.ResultError] of [InvalidIdentifier] issues, or nil. A label setting that
// breaks the rule is reported once and alone. A schema name that breaks it is reported once for each schema
// that declares a non-abstract type, and a name over [MaxIdentifier] once, at its first declaration.
func (l Labels) CheckIdentifiers(s schema.Schema) error {
	collector := diag.NewCollector(diag.NoLimit)
	sep := l.separator()
	if problem := settingProblem(l.Prefix, sep); problem != "" {
		collector.Collect(InvalidIdentifierIssue(
			fmt.Sprintf("label prefix %q and separator %q compose no node label: %s", l.Prefix, sep, problem),
			"", problem).Build())
		return collector.Err()
	}
	for member := range s.Closure() {
		name := member.Name()
		problem := schemaNameProblem(name, sep)
		if problem == "" || !labelsAType(member) {
			continue
		}
		collector.Collect(InvalidIdentifierIssue(
			fmt.Sprintf("schema %q composes no node label: %s", name, problem),
			name, problem).Build())
	}
	checkLengths(collector, s, l)
	return collector.Err()
}

// MaxIdentifier is the most characters Neo4j 5.26 and 2026.10 Enterprise store in a label, a relationship
// type or a property key. Community stores more, and the rule holds a schema to the bound both editions keep.
const MaxIdentifier = 16383

// checkLengths reports each label, relationship type and property key of s's closure over [MaxIdentifier],
// once by name. Every part of a name is ASCII, so its length in bytes is its count of characters.
func checkLengths(collector *diag.Collector, s schema.Schema, l Labels) {
	report := func(what, name string, span location.Span) {
		n := len(name)
		if n <= MaxIdentifier {
			return
		}
		reason := fmt.Sprintf("Neo4j stores at most %d characters in a label, a relationship type or a property key", MaxIdentifier)
		collector.Collect(InvalidIdentifierIssue(
			fmt.Sprintf("the %s %s has %d characters: %s", what, clip(name), n, reason), "", reason).
			WithSpan(span).Build())
	}
	keys := make(map[string]struct{})
	key := func(p schema.Property) {
		if _, seen := keys[p.Name()]; !seen {
			keys[p.Name()] = struct{}{}
			report("property key", p.Name(), p.Span())
		}
	}
	for t, label := range l.LabeledTypes(s) {
		report("label", label, t.Span())
		for p := range t.AllProperties() {
			key(p)
		}
	}
	for _, rel := range Relationships(s) {
		report("relationship type", rel.Type, rel.Relations[0].Span())
		for _, r := range rel.Relations {
			for p := range r.Properties() {
				key(p)
			}
		}
	}
}

// clip quotes name, cut to its first 32 bytes when it is longer.
func clip(name string) string {
	const keep = 32
	if len(name) <= keep {
		return fmt.Sprintf("%q", name)
	}
	return fmt.Sprintf("%q...", name[:keep])
}

// labelsAType reports whether s declares a non-abstract type, the only kind a label is composed for.
func labelsAType(s schema.Schema) bool {
	for t := range s.Types() {
		if !t.IsAbstract() {
			return true
		}
	}
	return false
}

// settingProblem returns why a label prefix and separator compose no label, or "". sep is the separator in
// effect, never empty.
func settingProblem(prefix, sep string) string {
	if prefix != "" && !hasIdentifierCharacters(prefix) {
		return "the prefix " + reasonCharacters
	}
	if !hasIdentifierTail(sep) {
		return "the separator is not ASCII letters, digits and underscores"
	}
	return ""
}

// schemaNameProblem returns why a schema's name composes no label under sep, or "".
func schemaNameProblem(name, sep string) string {
	if strings.Index(name+sep, sep) != len(name) {
		return fmt.Sprintf("the separator %q occurs in the name or runs into it from the name's end, so the label reads two ways", sep)
	}
	return ""
}

// InvalidIdentifierIssue builds the issue [Labels.CheckIdentifiers] emits. schemaName is empty when the break
// is no schema name's.
func InvalidIdentifierIssue(msg, schemaName, reason string) *diag.IssueBuilder {
	b := diag.NewIssue(diag.Error, InvalidIdentifier, msg).
		WithDetail(diag.DetailKeyFormat, "neo4j").
		WithDetail(diag.DetailKeyDetail, reason)
	if schemaName != "" {
		b = b.WithDetail(diag.DetailKeySchemaName, schemaName)
	}
	return b
}
