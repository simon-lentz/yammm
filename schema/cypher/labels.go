package cypher

import (
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema"
)

// QuoteIdentifier quotes name for Cypher, so Neo4j reads the result as name itself, whatever it holds, as a
// label, relationship type, property key or constraint or index name. A name is UTF-8 text: Neo4j stores a
// byte that is not UTF-8 as U+FFFD.
func QuoteIdentifier(name string) string {
	return mapping.QuoteIdentifier(name)
}

// Label returns the Neo4j node label of t: LabelPrefix, the name of the schema that declares t,
// LabelSeparator ("__" when empty) and t's name, as in "book_catalog__Publisher". It judges nothing:
// [Config.CheckLabels] does, and an abstract type gets a label too, though no node carries it.
func (c Config) Label(t schema.Type) string {
	return c.labels().Label(t)
}

// CheckLabels judges the labels of s's import closure under c by the label rule the package doc's Labels
// section states. The breaks are returned as one *[diag.ResultError], one [E_NEO4J_INVALID_IDENTIFIER] each,
// or nil when there is none. A break of c's settings is reported alone, and a schema name's break once per
// schema that labels a type. It panics on a zero s.
func (c Config) CheckLabels(s schema.Schema) error {
	if s.IsZero() {
		panic("cypher.Config.CheckLabels: zero Schema")
	}
	return c.labels().Check(s)
}
