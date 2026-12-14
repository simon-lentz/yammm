package mapping

import (
	"fmt"
	"iter"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// InvalidIdentifier is the code [Labels.Check] raises. schema/cypher exports it as
// E_NEO4J_INVALID_IDENTIFIER.
var InvalidIdentifier = diag.NewCode("E_NEO4J_INVALID_IDENTIFIER")

// Labels composes node labels: Prefix + schema name + Separator + type name. An empty Separator means
// [DefaultSeparator]. [Labels.Check] judges the rule a label must keep.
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

// Check judges the labels of s's import closure by the package doc's Label Rule, and returns the breaks as
// one *[diag.ResultError] of [InvalidIdentifier] issues, or nil. A label setting that breaks the rule is
// reported once and alone. A schema name that breaks it is reported once for each schema that declares a
// non-abstract type.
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

// InvalidIdentifierIssue builds the issue [Labels.Check] emits. schemaName is empty when the label setting is
// the break.
func InvalidIdentifierIssue(msg, schemaName, reason string) *diag.IssueBuilder {
	b := diag.NewIssue(diag.Error, InvalidIdentifier, msg).
		WithDetail(diag.DetailKeyFormat, "neo4j").
		WithDetail(diag.DetailKeyDetail, reason)
	if schemaName != "" {
		b = b.WithDetail(diag.DetailKeySchemaName, schemaName)
	}
	return b
}
