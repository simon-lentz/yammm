package neo4j

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"math/bits"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// RemoteConstraint is a constraint as [ShowConstraints] reports it, parsed by [ParseConstraints].
type RemoteConstraint struct {
	Name string

	// Type is verbatim what the server reported, such as "NODE_PROPERTY_UNIQUENESS".
	Type string

	EntityType    string // [cypher.EntityNode] or [cypher.EntityRelationship]
	LabelsOrTypes []string
	Properties    []string
	PropertyType  string // Enforced type of a property type constraint; empty for every other kind
	EnforcedLabel string // The label that a rule of a graph type requires; empty for every other kind

	// Classification is "dependent" for a rule that an element of the graph type states, "independent" for a
	// constraint that states one rule of its own, and "undesignated" for a key or a uniqueness constraint. A
	// dependent rule has a generated name, and the server drops it with its element alone.
	Classification string

	CreateStatement string // Empty for a dependent rule
}

// isElementRule reports whether rc is a rule of an element that [RemoteElements] rebuilds.
func (rc RemoteConstraint) isElementRule() bool {
	return strings.EqualFold(rc.Classification, "dependent") && len(rc.LabelsOrTypes) == 1 && rc.hasElementKind()
}

func (rc RemoteConstraint) isSingleRule() bool {
	return strings.EqualFold(rc.Classification, "independent")
}

// hasElementKind reports whether rc is of a kind that a [RemoteElement] holds. A later server can report another.
func (rc RemoteConstraint) hasElementKind() bool {
	switch kind := strings.ToUpper(rc.Type); kind {
	case nodeLabelExistence, relationshipSourceLabel, relationshipTargetLabel:
		return true
	default:
		return strings.HasSuffix(kind, propertyTypeSuffix) || strings.HasSuffix(kind, propertyExistenceSuffix)
	}
}

// isNodeKey reports whether rc makes a node key unique, as a schema's declared constraint does.
func (rc RemoteConstraint) isNodeKey() bool {
	return strings.EqualFold(rc.EntityType, cypher.EntityNode) &&
		(strings.EqualFold(rc.Type, nodePropertyUniqueness) || strings.EqualFold(rc.Type, "NODE_KEY"))
}

// missingColumns names the [ShowConstraints] columns that a server always reports for rc's kind and rc does not
// hold.
func (rc RemoteConstraint) missingColumns() []string {
	kind := strings.ToUpper(rc.Type)
	var missing []string
	for _, column := range []struct {
		name   string
		absent bool
	}{
		{"type", rc.Type == ""},
		{"entityType", rc.EntityType == ""},
		{"labelsOrTypes", len(rc.LabelsOrTypes) == 0},
		{"classification", rc.Classification == ""},
		{"propertyType", rc.PropertyType == "" && strings.HasSuffix(kind, propertyTypeSuffix)},
		{"enforcedLabel", rc.EnforcedLabel == "" && (kind == nodeLabelExistence || kind == relationshipSourceLabel || kind == relationshipTargetLabel)},
	} {
		if column.absent {
			missing = append(missing, column.name)
		}
	}
	return missing
}

const (
	nodePropertyUniqueness = "NODE_PROPERTY_UNIQUENESS"

	propertyTypeSuffix      = "_PROPERTY_TYPE"
	propertyExistenceSuffix = "_PROPERTY_EXISTENCE"

	// Only a graph type holds a rule of these types.
	nodeLabelExistence      = "NODE_LABEL_EXISTENCE"
	relationshipSourceLabel = "RELATIONSHIP_SOURCE_LABEL"
	relationshipTargetLabel = "RELATIONSHIP_TARGET_LABEL"
)

// RemoteElement is one element type of a database's graph type, as [RemoteElements] rebuilds it. Drop it with
// [cypher.DropElementStatement].
type RemoteElement struct {
	EntityType     string // [cypher.EntityNode] or [cypher.EntityRelationship]
	LabelOrType    string
	Source, Target string                   // The label at each end of a relationship; empty for an open end
	ImpliedLabels  []string                 // The other labels that each node of the label must have, sorted
	Properties     []cypher.ElementProperty // Sorted by name; TypeExpr is "ANY" where no type is stated
}

// RemoteElements returns the elements that the dependent rows of constraints state, the nodes' first, then by
// label or relationship type. It leaves out a row of a kind that no RemoteElement holds.
func RemoteElements(constraints []RemoteConstraint) []RemoteElement {
	elements := make(map[elementKey]*RemoteElement)
	properties := make(map[elementKey]map[string]cypher.ElementProperty)
	for _, rc := range constraints {
		if !rc.isElementRule() {
			continue
		}
		key := elementKey{strings.ToUpper(rc.EntityType), rc.LabelsOrTypes[0]}
		e, known := elements[key]
		if !known {
			e = &RemoteElement{EntityType: key.entityType, LabelOrType: key.name}
			elements[key], properties[key] = e, make(map[string]cypher.ElementProperty)
		}
		kind := strings.ToUpper(rc.Type)
		switch kind {
		case nodeLabelExistence:
			e.ImpliedLabels = append(e.ImpliedLabels, rc.EnforcedLabel)
		case relationshipSourceLabel:
			e.Source = rc.EnforcedLabel
		case relationshipTargetLabel:
			e.Target = rc.EnforcedLabel
		}
		for _, name := range rc.Properties {
			p, stated := properties[key][name]
			if !stated {
				p = cypher.ElementProperty{Name: name, TypeExpr: "ANY"}
			}
			if rc.PropertyType != "" {
				p.TypeExpr = rc.PropertyType
			}
			p.Required = p.Required || strings.HasSuffix(kind, propertyExistenceSuffix)
			properties[key][name] = p
		}
	}
	keys := slices.SortedFunc(maps.Keys(elements), func(a, b elementKey) int {
		return cmp.Or(cmp.Compare(a.entityType, b.entityType), cmp.Compare(a.name, b.name))
	})
	var out []RemoteElement
	for _, key := range keys {
		e := elements[key]
		slices.Sort(e.ImpliedLabels)
		for _, name := range slices.Sorted(maps.Keys(properties[key])) {
			e.Properties = append(e.Properties, properties[key][name])
		}
		out = append(out, *e)
	}
	return out
}

// RemoteIndex is an index as [ShowIndexes] reports it, parsed by [ParseIndexes]. The index backing a
// constraint is one.
type RemoteIndex struct {
	Name          string
	Type          string // "RANGE", "TEXT", "POINT", "FULLTEXT", "VECTOR" or "LOOKUP"
	EntityType    string // [cypher.EntityNode] or [cypher.EntityRelationship]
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

// missingColumns names the [ShowIndexes] columns that a server always reports and ri does not hold.
func (ri RemoteIndex) missingColumns() []string {
	var missing []string
	if ri.Type == "" {
		missing = append(missing, "type")
	}
	if ri.EntityType == "" {
		missing = append(missing, "entityType")
	}
	return missing
}

// IsOnline reports whether the index serves queries. An unreported state is treated as online.
func (ri RemoteIndex) IsOnline() bool {
	return ri.State == "" || strings.EqualFold(ri.State, "ONLINE")
}

// VectorDimensions returns a VECTOR index's dimension, or (0, false) when the index reports none that is a
// whole number in int's range. A server accepts a VECTOR index created without vector.dimensions and reports
// none for it.
func (ri RemoteIndex) VectorDimensions() (int, bool) {
	return toInt(ri.indexConfig()["vector.dimensions"])
}

// VectorSimilarity returns a VECTOR index's similarity function, or ("", false) when the index reports none.
// The value is in the server's casing, "COSINE" where the schema side is "cosine", so compare it
// case-insensitively.
func (ri RemoteIndex) VectorSimilarity() (string, bool) {
	s, ok := ri.indexConfig()["vector.similarity_function"].(string)
	return s, ok
}

func (ri RemoteIndex) indexConfig() map[string]any {
	cfg, _ := ri.Options["indexConfig"].(map[string]any) //nolint:errcheck // a nil config is an absent one
	return cfg
}

// ShowConstraints is the Cypher query for fetching all constraints. Pass its results to [ParseConstraints]. It
// names its Cypher version, since another version can spell a constraint's type otherwise.
const ShowConstraints = "CYPHER 25 SHOW CONSTRAINTS YIELD name, type, entityType, labelsOrTypes, properties, propertyType, enforcedLabel, classification, createStatement"

// ShowIndexes is the Cypher query for fetching every index. Pass its results to [ParseIndexes]. It includes
// LOOKUP indexes and the indexes backing constraints, since each can block a declaration's create.
const ShowIndexes = "CYPHER 25 SHOW INDEXES YIELD name, type, entityType, labelsOrTypes, properties, options, state, owningConstraint"

// ParseConstraints parses [ShowConstraints] output, each record from the driver's Record.AsMap(). It refuses a
// record that lacks a value the server always reports for its kind with a plain error naming both.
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
			EnforcedLabel:   parseStringField(rec, "enforcedLabel"),
			Classification:  parseStringField(rec, "classification"),
			CreateStatement: parseStringField(rec, "createStatement"),
		}
		if missing := rc.missingColumns(); len(missing) > 0 {
			return nil, fmt.Errorf("record %d: constraint %q reports no %s", i, name, strings.Join(missing, ", "))
		}
		result = append(result, rc)
	}
	return result, nil
}

// ParseIndexes parses [ShowIndexes] output, each record from the driver's Record.AsMap(). It refuses a record
// with no name, type or entity type with a plain error, and the result shares no map or list with records.
func ParseIndexes(records []map[string]any) ([]RemoteIndex, error) {
	result := make([]RemoteIndex, 0, len(records))
	for i, rec := range records {
		name := parseStringField(rec, "name")
		if name == "" {
			return nil, fmt.Errorf("record %d: missing index name", i)
		}
		ri := RemoteIndex{
			Name:             name,
			Type:             parseStringField(rec, "type"),
			EntityType:       parseStringField(rec, "entityType"),
			LabelsOrTypes:    parseStringSliceField(rec, "labelsOrTypes"),
			Properties:       parseStringSliceField(rec, "properties"),
			Options:          parseMapField(rec, "options"),
			State:            parseStringField(rec, "state"),
			OwningConstraint: parseStringField(rec, "owningConstraint"),
		}
		if missing := ri.missingColumns(); len(missing) > 0 {
			return nil, fmt.Errorf("record %d: index %q reports no %s", i, name, strings.Join(missing, ", "))
		}
		result = append(result, ri)
	}
	return result, nil
}

func parseStringField(rec map[string]any, key string) string {
	s, _ := rec[key].(string) //nolint:errcheck // a column of another type reads as absent
	return s
}

// parseStringSliceField converts the driver's []any, dropping each element that is no string.
func parseStringSliceField(rec map[string]any, key string) []string {
	list, ok := rec[key].([]any)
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
	m, ok := rec[key].(map[string]any)
	if !ok {
		return nil
	}
	return immutable.WrapProperties(m).Clone()
}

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
		limit := math.Ldexp(1, bits.UintSize-1)
		if n != math.Trunc(n) || n < -limit || n >= limit {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}
