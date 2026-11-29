package cypher

import (
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema"
)

// QuoteIdentifier backtick-quotes name, doubles each backtick in it and escapes
// each backslash, so Neo4j reads the result as name itself, whatever it holds,
// as a label, relationship type, property key or constraint or index name. A
// name is UTF-8 text: Neo4j stores a byte that is not UTF-8 as U+FFFD.
// Every name this package and [github.com/simon-lentz/yammm/neo4j] take from a
// schema, a caller or a database and write into Cypher is quoted so, and Cypher
// written by hand beside theirs quotes a name through it to match.
func QuoteIdentifier(name string) string {
	return mapping.QuoteIdentifier(name)
}

// Label returns the Neo4j node label of t: LabelPrefix + the name of the
// schema that declares t + LabelSeparator ("__" when empty) + t's name, each
// as written, as in "book_catalog__Publisher". [Config.CheckLabels] judges the
// result; an abstract type gets the string too, though no node carries it.
func (c Config) Label(t schema.Type) string {
	return c.labels().Label(t)
}

// CheckLabels judges the labels of s's IMPORT CLOSURE under c, one
// [E_NEO4J_INVALID_IDENTIFIER] per break of the label rule: a break of c's
// settings is reported alone, and a schema name's break once per schema that
// labels a type (the package doc's Labels section). A label that keeps the
// rule decodes to one (schema, type) pair, so no two types share one. The
// breaks are returned as one *[diag.ResultError], nil when there is none, and
// a zero Schema panics; every generator and the neo4j write path call it and
// refuse the schema on its error.
func (c Config) CheckLabels(s schema.Schema) error {
	if s.IsZero() {
		panic("cypher.Config.CheckLabels: zero Schema")
	}
	return c.labels().Check(s)
}
