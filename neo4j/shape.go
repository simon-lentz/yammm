package neo4j

import (
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// nodeShape is the Neo4j representation of one yammm type.
type nodeShape struct {
	label       string
	primaryKeys []string

	// immutableKeys are the type's @writeOnce properties; see [immutableKeysFor].
	immutableKeys []string

	// keyConstraints maps each primary key to its constraint. A merge key bound raw where its property is
	// coerced matches nothing.
	keyConstraints map[string]schema.Constraint
}

// graphShape is each non-abstract closure type's [nodeShape], by identity, since two schemas can share a type
// name.
type graphShape struct {
	types map[schema.TypeID]nodeShape
}

// shapeFor derives the [graphShape] of s's whole import closure. Its error is [cypher.Config.CheckIdentifiers]'
// refusal.
func shapeFor(c cypher.Config, s schema.Schema) (*graphShape, error) {
	if err := c.CheckIdentifiers(s); err != nil {
		return nil, err
	}
	shape := &graphShape{types: make(map[schema.TypeID]nodeShape)}
	labels := mapping.Labels{Prefix: c.LabelPrefix, Separator: c.LabelSeparator}
	for t, label := range labels.LabeledTypes(s) {
		recordShape(shape, t, label)
	}
	return shape, nil
}

func writeShape(c cypher.Config, snap graph.Snapshot) (*graphShape, error) {
	if snap.IsZero() {
		return nil, ErrZeroSnapshot
	}
	shapes, err := shapeFor(c, snap.Schema())
	if err != nil {
		return nil, fmt.Errorf("label the schema's types: %w", err)
	}
	return shapes, nil
}

func recordShape(shape *graphShape, t schema.Type, label string) {
	var primary []string
	keyConstraints := make(map[string]schema.Constraint)
	for pk := range t.PrimaryKeys() {
		if pkName := strings.TrimSpace(pk.Name()); pkName != "" {
			primary = append(primary, pkName)
			keyConstraints[pkName] = pk.Constraint()
		}
	}

	shape.types[t.ID()] = nodeShape{
		label:          label,
		primaryKeys:    primary,
		immutableKeys:  immutableKeysFor(t),
		keyConstraints: keyConstraints,
	}
}
