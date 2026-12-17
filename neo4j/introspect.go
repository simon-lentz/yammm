package neo4j

import (
	"fmt"
	"math"
	"strings"
)

// RemoteConstraint is a constraint as [ShowConstraints] reports it, parsed by [ParseConstraints].
type RemoteConstraint struct {
	Name string

	// Type is verbatim what the server reported. The spelling of a uniqueness kind follows the Cypher
	// language the query runs under: CYPHER 5 reports "UNIQUENESS" and "RELATIONSHIP_UNIQUENESS", and CYPHER
	// 25 "NODE_PROPERTY_UNIQUENESS" and "RELATIONSHIP_PROPERTY_UNIQUENESS". [ShowConstraints] names no
	// language, so the database's default decides, and a consumer that switches on Type must accept both
	// spellings.
	Type string

	EntityType      string // "NODE" or "RELATIONSHIP"
	LabelsOrTypes   []string
	Properties      []string
	PropertyType    string // Enforced type of a property type constraint; empty for every other kind
	CreateStatement string
}

// RemoteIndex is an index as [ShowIndexes] reports it, parsed by [ParseIndexes]. The index backing a
// constraint is one.
type RemoteIndex struct {
	Name          string
	Type          string // "RANGE", "TEXT", "POINT", "FULLTEXT", "VECTOR" or "LOOKUP"
	EntityType    string // "NODE" or "RELATIONSHIP"
	LabelsOrTypes []string
	Properties    []string
	Options       map[string]any // Nil if absent; a vector index's settings are under "indexConfig"

	// State is "ONLINE", "POPULATING" or "FAILED", or empty when the server did not report it. Only an ONLINE
	// index serves queries.
	State string

	// OwningConstraint names the constraint this index backs, or is empty for a standalone index. A backing
	// index is created and dropped with its constraint, so [RemoteIndex.Declarable] refuses it. [ShowIndexes]
	// yields these rows, so a consumer that filters rows itself must test this field.
	OwningConstraint string
}

// IsOnline reports whether the index serves queries. An unreported state is treated as online.
func (ri RemoteIndex) IsOnline() bool {
	return ri.State == "" || strings.EqualFold(ri.State, "ONLINE")
}

// VectorDimensions returns a VECTOR index's dimension, or (0, false) when the index reports none that is a
// whole number in int's range. A server accepts a VECTOR index created without vector.dimensions and reports
// none for it.
func (ri RemoteIndex) VectorDimensions() (int, bool) {
	cfg, ok := ri.indexConfig()
	if !ok {
		return 0, false
	}
	return toInt(cfg["vector.dimensions"])
}

// VectorSimilarity returns a VECTOR index's similarity function, or ("", false) when the index reports none.
// The value is in the server's casing, "COSINE" where the schema side is "cosine", so compare it
// case-insensitively.
func (ri RemoteIndex) VectorSimilarity() (string, bool) {
	cfg, ok := ri.indexConfig()
	if !ok {
		return "", false
	}
	s, ok := cfg["vector.similarity_function"].(string)
	if !ok {
		return "", false
	}
	return s, true
}

func (ri RemoteIndex) indexConfig() (map[string]any, bool) {
	if ri.Options == nil {
		return nil, false
	}
	cfg, ok := ri.Options["indexConfig"].(map[string]any)
	if !ok {
		return nil, false
	}
	return cfg, true
}

// ShowConstraints is the Cypher query for fetching all constraints. Pass its results to [ParseConstraints].
const ShowConstraints = "SHOW CONSTRAINTS YIELD name, type, entityType, labelsOrTypes, properties, propertyType, createStatement"

// ShowIndexes is the Cypher query for fetching every index. Pass its results to [ParseIndexes]. It includes
// LOOKUP indexes and the indexes backing constraints, since each can block a declaration's create.
const ShowIndexes = "SHOW INDEXES YIELD name, type, entityType, labelsOrTypes, properties, options, state, owningConstraint"

// ParseConstraints parses [ShowConstraints] output, each record from the driver's Record.AsMap(). It refuses
// a record with no name, and a property type constraint's record with no propertyType, with a plain error
// naming the record.
func ParseConstraints(records []map[string]any) ([]RemoteConstraint, error) {
	result := make([]RemoteConstraint, 0, len(records))
	for i, rec := range records {
		name := parseStringField(rec, "name")
		if name == "" {
			return nil, fmt.Errorf("record %d: missing constraint name", i)
		}
		rc := RemoteConstraint{
			Name:            name,
			Type:            parseStringField(rec, "type"),
			EntityType:      parseStringField(rec, "entityType"),
			LabelsOrTypes:   parseStringSliceField(rec, "labelsOrTypes"),
			Properties:      parseStringSliceField(rec, "properties"),
			PropertyType:    parseStringField(rec, "propertyType"),
			CreateStatement: parseStringField(rec, "createStatement"),
		}
		if reportsNoPropertyType(rc) {
			return nil, fmt.Errorf("record %d: property type constraint %q reports no propertyType", i, name)
		}
		result = append(result, rc)
	}
	return result, nil
}

// ParseIndexes parses [ShowIndexes] output, each record from the driver's Record.AsMap(). It refuses a record
// with no name with a plain error, and the result shares no map or list with records.
func ParseIndexes(records []map[string]any) ([]RemoteIndex, error) {
	result := make([]RemoteIndex, 0, len(records))
	for i, rec := range records {
		name := parseStringField(rec, "name")
		if name == "" {
			return nil, fmt.Errorf("record %d: missing index name", i)
		}

		result = append(result, RemoteIndex{
			Name:             name,
			Type:             parseStringField(rec, "type"),
			EntityType:       parseStringField(rec, "entityType"),
			LabelsOrTypes:    parseStringSliceField(rec, "labelsOrTypes"),
			Properties:       parseStringSliceField(rec, "properties"),
			Options:          parseMapField(rec, "options"),
			State:            parseStringField(rec, "state"),
			OwningConstraint: parseStringField(rec, "owningConstraint"),
		})
	}
	return result, nil
}

func parseStringField(rec map[string]any, key string) string {
	v, ok := rec[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

// parseStringSliceField converts the driver's []any, dropping each element that is no string.
func parseStringSliceField(rec map[string]any, key string) []string {
	v, ok := rec[key]
	if !ok || v == nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	result := make([]string, 0, len(list))
	for _, elem := range list {
		if s, ok := elem.(string); ok {
			result = append(result, s)
		}
	}
	return result
}

// parseMapField copies the map at every depth, so a caller that reuses its records cannot change a parsed
// index's Options.
func parseMapField(rec map[string]any, key string) map[string]any {
	v, ok := rec[key]
	if !ok || v == nil {
		return nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	return cloneNestedMap(m)
}

func cloneNestedMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneNestedMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = cloneValue(e)
		}
		return out
	default:
		return v
	}
}

// intBits is the platform's int width.
const intBits = 32 << (^uint(0) >> 63)

// toInt coerces a driver's numeric value to int. A float64 that is no whole number or does not fit an int is
// refused, since a truncated dimension could compare equal to the declared one.
func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case int64:
		if int64(int(n)) != n {
			return 0, false
		}
		return int(n), true
	case int:
		return n, true
	case float64:
		// float64(math.MaxInt) rounds up to 2^(bits-1), one past the range, so the upper bound is exclusive.
		limit := math.Ldexp(1, intBits-1)
		if n != math.Trunc(n) || n < -limit || n >= limit {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}
