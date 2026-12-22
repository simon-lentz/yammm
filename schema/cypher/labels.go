package cypher

import (
	"fmt"
	"iter"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// separator returns the separator in effect, never empty.
func (c Config) separator() string {
	if c.LabelSeparator == "" {
		return "__"
	}
	return c.LabelSeparator
}

// Label returns the Neo4j node label of t: LabelPrefix, the name of the schema that declares t,
// LabelSeparator ("__" when empty) and t's name, as in "book_catalog__Publisher". It judges nothing:
// [Config.CheckIdentifiers] does, and an abstract type gets a label too, though no node carries it.
func (c Config) Label(t schema.Type) string {
	return c.LabelPrefix + t.SchemaName() + c.separator() + t.Name()
}

// Labels returns an iterator over each type s writes nodes for, with its [Config.Label]: every non-abstract
// type of the import closure of s, in closure order then declaration order. It judges no label. It panics on
// a zero s.
func (c Config) Labels(s schema.Schema) iter.Seq2[schema.Type, string] {
	if s.IsZero() {
		panic("cypher.Config.Labels: zero Schema")
	}
	return func(yield func(schema.Type, string) bool) {
		for t := range nodeTypes(s) {
			if !yield(t, c.Label(t)) {
				return
			}
		}
	}
}

// CheckIdentifiers judges the labels, relationship types and property keys of s's import closure under c by
// the rule the package doc's Identifiers section states. The breaks are returned as one
// *[diagnostic.ResultError], one [E_NEO4J_INVALID_IDENTIFIER] each, or nil when there is none. A break of c's
// settings is reported alone. It panics on a zero s.
func (c Config) CheckIdentifiers(s schema.Schema) error {
	if s.IsZero() {
		panic("cypher.Config.CheckIdentifiers: zero Schema")
	}
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	sep := c.separator()
	if problem := settingProblem(c.LabelPrefix, sep); problem != "" {
		collector.Collect(invalidIdentifierIssue(
			fmt.Sprintf("label prefix %q and separator %q compose no node label: %s", c.LabelPrefix, sep, problem),
			"", problem).Build())
		return collector.Err()
	}
	for member := range s.Closure() {
		name := member.Name()
		problem := schemaNameProblem(name, sep)
		if problem == "" || !labelsAType(member) {
			continue
		}
		collector.Collect(invalidIdentifierIssue(
			fmt.Sprintf("schema %q composes no node label: %s", name, problem),
			name, problem).Build())
	}
	c.checkLengths(collector, s)
	return collector.Err()
}

// maxIdentifier is the most characters Neo4j 5.26 and 2026.10 Enterprise store in a label, a relationship
// type or a property key. Community stores more, and the rule holds a schema to the bound both editions keep.
const maxIdentifier = 16383

// checkLengths reports each label, relationship type and property key of s's closure over [maxIdentifier],
// once by name. Every part of a name is ASCII, so its length in bytes is its count of characters.
func (c Config) checkLengths(collector *diagnostic.Collector, s schema.Schema) {
	report := func(what, name string, span location.Span) {
		n := len(name)
		if n <= maxIdentifier {
			return
		}
		reason := fmt.Sprintf("Neo4j stores at most %d characters in a label, a relationship type or a property key", maxIdentifier)
		collector.Collect(invalidIdentifierIssue(
			fmt.Sprintf("the %s %q... has %d characters: %s", what, name[:32], n, reason), "", reason).
			WithSpan(span).Build())
	}
	keys := make(map[string]struct{})
	key := func(p schema.Property) {
		if _, seen := keys[p.Name()]; !seen {
			keys[p.Name()] = struct{}{}
			report("property key", p.Name(), p.Span())
		}
	}
	for t, label := range c.Labels(s) {
		report("label", label, t.Span())
		for p := range t.AllProperties() {
			key(p)
		}
	}
	for _, rel := range relationships(s) {
		report("relationship type", rel.name, rel.relations[0].Span())
		for _, r := range rel.relations {
			for p := range r.Properties() {
				key(p)
			}
		}
	}
}

// labelsAType reports whether s declares a non-abstract type, the only kind a label is composed for.
func labelsAType(s schema.Schema) bool {
	for t := range s.Types() {
		if t.Kind() != schema.TypeAbstract {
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

// invalidIdentifierIssue builds the issue [Config.CheckIdentifiers] emits. schemaName is empty when the break
// is no schema name's.
func invalidIdentifierIssue(msg, schemaName, reason string) *diagnostic.IssueBuilder {
	b := diagnostic.NewIssue(diagnostic.Error, E_NEO4J_INVALID_IDENTIFIER, msg).
		WithDetail(diagnostic.DetailKeyFormat, "neo4j").
		WithDetail(diagnostic.DetailKeyDetail, reason)
	if schemaName != "" {
		b = b.WithDetail(diagnostic.DetailKeySchemaName, schemaName)
	}
	return b
}
