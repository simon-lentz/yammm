package mapping

import (
	"fmt"
	"iter"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// InvalidIdentifier is the code the label rule raises: schema/cypher exports
// it as E_NEO4J_INVALID_IDENTIFIER, and neo4j's write path raises it through
// [Labels.Check]. A label prefix or separator that composes no label, or a
// schema name a label cannot decode, draws it.
var InvalidIdentifier = diag.NewCode("E_NEO4J_INVALID_IDENTIFIER")

// Labels composes node labels: Prefix + schema name + Separator + type name.
// An empty Separator means [DefaultSeparator]. [Labels.Check] states the rule a
// composed label must keep.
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

// Label returns t's node label, composed from the name of the schema that
// declares t and t's own name, each as written.
func (l Labels) Label(t schema.Type) string {
	return l.Prefix + t.SchemaName() + l.separator() + t.Name()
}

// LabeledTypes yields each (type, label) pair for the non-abstract types of s
// and of every schema in its import closure, in closure order then schema
// declaration order, without judging the label. The package doc states the
// invariant every caller relies on.
func (l Labels) LabeledTypes(s schema.Schema) iter.Seq2[schema.Type, string] {
	return func(yield func(schema.Type, string) bool) {
		for member := range s.Closure() {
			for t := range member.Types() {
				if t.IsAbstract() {
					continue
				}
				// An imported type keeps the label its declaring schema gives it,
				// which is the label its nodes are written under.
				if !yield(t, l.Label(t)) {
					return
				}
			}
		}
	}
}

// Check judges s's labels by the parts of the label rule no load holds, one
// [InvalidIdentifier] per break; the package doc's Label Rule section states
// the rule. A label setting that breaks it is reported once, and nothing else
// is then judged. A schema name that breaks it is reported once for each
// schema of s's import closure that declares a non-abstract type. The breaks
// are returned as one *[diag.ResultError], nil when there is none.
func (l Labels) Check(s schema.Schema) error {
	collector := diag.NewCollector(0)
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
	return collector.Err()
}

// labelsAType reports whether s declares a non-abstract type, which is the
// only kind a label is composed for.
func labelsAType(s schema.Schema) bool {
	for t := range s.Types() {
		if !t.IsAbstract() {
			return true
		}
	}
	return false
}

// settingProblem returns why a label prefix and separator compose no label,
// or "". sep is the separator in effect, never empty.
func settingProblem(prefix, sep string) string {
	if prefix != "" && !hasIdentifierCharacters(prefix) {
		return "the prefix " + reasonCharacters
	}
	if !hasIdentifierTail(sep) {
		return "the separator is not ASCII letters, digits and underscores"
	}
	return ""
}

// schemaNameProblem returns why a schema's name composes no label under sep,
// or "": the separator must neither occur in the name nor run into it from its
// end, so a label decodes one way.
func schemaNameProblem(name, sep string) string {
	if strings.Index(name+sep, sep) != len(name) {
		return fmt.Sprintf("the separator %q occurs in the name or runs into it from the name's end, so the label reads two ways", sep)
	}
	return ""
}

// InvalidIdentifierIssue builds the one [InvalidIdentifier] [Labels.Check]
// emits, with reason as its detail and schemaName, when one schema's name is
// the break, as its schema detail.
func InvalidIdentifierIssue(msg, schemaName, reason string) *diag.IssueBuilder {
	b := diag.NewIssue(diag.Error, InvalidIdentifier, msg).
		WithDetail(diag.DetailKeyFormat, "neo4j").
		WithDetail(diag.DetailKeyDetail, reason)
	if schemaName != "" {
		b = b.WithDetail(diag.DetailKeySchemaName, schemaName)
	}
	return b
}
