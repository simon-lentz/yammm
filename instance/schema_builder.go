package instance

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnosticbuild"
	"github.com/simon-lentz/yammm/schema"
)

// SchemaBuilder builds a [RawInstance] of one schema type and reports shape faults at Build, each led by the
// file:line of the call that made it. It judges property, relation and edge-property names, target-key arity
// and (one) cardinality, and leaves values to [Validator.ValidateOne]. It takes no composition: set one in the
// Properties of the built RawInstance. A SchemaBuilder is not safe for concurrent use, and is not reusable
// after Build returns an error.
type SchemaBuilder struct {
	schema     schema.Schema
	typeName   string
	typ        schema.Type
	properties map[string]any
	edges      map[string]*edgeState
	faults     []buildFault
}

type edgeState struct {
	rel     schema.Relation
	calls   int
	targets []map[string]any
}

// BuilderFor returns a builder for typeName, which may carry an import alias ("cross.Person"). It refuses an
// unknown or abstract type as [Validator.ValidateOne] does, and panics on a zero s.
func BuilderFor(s schema.Schema, typeName string) (*SchemaBuilder, error) {
	if s.IsZero() {
		panic("instance.BuilderFor: zero Schema")
	}
	typ, found := s.ResolveTypeName(typeName)
	if !found {
		return nil, resultErr(createErrorResult(E_INSTANCE_TYPE_NOT_FOUND, typeNotFound(typeName), Provenance{}))
	}
	if res, refused := instantiationRefusal(typ, typeName, true, Provenance{}); refused {
		return nil, resultErr(res)
	}
	return &SchemaBuilder{
		schema:     s,
		typeName:   typeName,
		typ:        typ,
		properties: make(map[string]any),
		edges:      make(map[string]*edgeState),
	}, nil
}

// Property sets a property by its declared name. Build reports a name that is not a property.
func (b *SchemaBuilder) Property(name string, value any) *SchemaBuilder {
	callerPC := capturePC()
	prop, ok := b.typ.Property(name)
	if !ok {
		if _, isRelation := b.resolveRelation(name); isRelation {
			b.record(callerPC, b.otherKind(name, "is a relation, not a property"))
		} else {
			b.record(callerPC, unknownField(b.typeName, name, Provenance{}, path.Root))
		}
		return b
	}
	b.properties[prop.Name()] = value
	return b
}

// EdgeTo adds one edge to the association name, its declared or its field name. targetKey holds the target's
// primary key, one argument for each component. Build reports an edge on a composition, and a second target
// of a (one) association.
func (b *SchemaBuilder) EdgeTo(name string, targetKey ...any) *SchemaBuilder {
	callerPC := capturePC()
	b.addEdge(name, nil, targetKey, callerPC)
	return b
}

// EdgeWith is [SchemaBuilder.EdgeTo] with the edge's properties, each under its declared name. Build reports
// a name the association does not declare, and [Validator.ValidateOne] judges the values and a required edge
// property left out. The builder copies props.
func (b *SchemaBuilder) EdgeWith(name string, props map[string]any, targetKey ...any) *SchemaBuilder {
	callerPC := capturePC()
	b.addEdge(name, props, targetKey, callerPC)
	return b
}

// addEdge places a (many) edge at its call's index, refused calls counted.
func (b *SchemaBuilder) addEdge(name string, props map[string]any, targetKey []any, callerPC uintptr) {
	rel, ok := b.resolveRelation(name)
	if !ok {
		if _, isProperty := b.typ.Property(name); isProperty {
			b.record(callerPC, b.otherKind(name, "is a property, not a relation"))
		} else {
			b.record(callerPC, unknownField(b.typeName, name, Provenance{}, path.Root))
		}
		return
	}
	// A path costs an allocation, so one is built only for a fault.
	relPath := func() path.Path { return path.Root.Key(rel.FieldName()) }
	if rel.Kind() != schema.RelationAssociation {
		b.record(callerPC, shapeMismatch(rel,
			fmt.Sprintf("relation %q is a composition; the builder does not support composed children — construct the instance from raw data", rel.Name()),
			"association", "composition", Provenance{}, relPath()))
		return
	}
	st := b.edgeStateFor(rel)
	index := st.calls
	st.calls++
	targetPath := func() path.Path {
		if rel.IsMany() {
			return relPath().Index(index)
		}
		return relPath()
	}
	// The target's key is still judged, and the target still counts toward a (one) relation.
	var undeclared []string
	for key := range props {
		if _, ok := rel.Property(key); !ok {
			undeclared = append(undeclared, key)
		}
	}
	slices.Sort(undeclared)
	for _, key := range undeclared {
		b.record(callerPC, unknownEdgeField(rel, key, Provenance{}, targetPath()))
	}

	target, _ := resolveRelationTarget(b.schema, rel)
	obj := make(map[string]any, len(targetKey)+len(props))
	want := 0
	for pk := range target.PrimaryKeys() {
		if want < len(targetKey) {
			obj[fkPrefix+pk.Name()] = targetKey[want]
		}
		want++
	}
	switch got := len(targetKey); {
	case got < want:
		fields := targetKeyFields(slices.Collect(target.PrimaryKeys()))
		b.record(callerPC, missingTargetFields(rel, fields, fields[:got], Provenance{}, targetPath()))
		return
	case got > want:
		b.record(callerPC, shapeMismatch(rel,
			fmt.Sprintf("edge %s: target key has %d component(s), got %d", rel.Name(), want, got),
			strconv.Itoa(want), strconv.Itoa(got), Provenance{}, targetPath()))
		return
	}
	maps.Copy(obj, props)
	st.targets = append(st.targets, obj)
	// Each excess target is a call the caller has to delete, so each is recorded at its own.
	if !rel.IsMany() && len(st.targets) > 1 {
		b.record(callerPC, shapeMismatch(rel,
			fmt.Sprintf("edge %s: expected object, got array: this call adds target %d", rel.Name(), len(st.targets)),
			"object", "array", Provenance{}, relPath()))
	}
}

func (b *SchemaBuilder) edgeStateFor(rel schema.Relation) *edgeState {
	st, ok := b.edges[rel.Name()]
	if !ok {
		st = &edgeState{rel: rel}
		b.edges[rel.Name()] = st
	}
	return st
}

// Build returns the RawInstance, whose property map and edge objects are copies. When any call made a fault
// it returns a *[diagnostic.ResultError] holding one issue for each, under the validator's codes.
func (b *SchemaBuilder) Build() (RawInstance, error) {
	if len(b.faults) > 0 {
		c := diagnostic.NewCollector(diagnostic.NoLimit)
		for _, f := range b.faults {
			c.Collect(f.render(b.typeName))
		}
		return RawInstance{}, c.Err()
	}

	out := make(map[string]any, len(b.properties)+len(b.edges))
	maps.Copy(out, b.properties)

	for _, st := range b.edges {
		if st.rel.IsMany() {
			arr := make([]any, len(st.targets))
			for i, t := range st.targets {
				arr[i] = maps.Clone(t)
			}
			out[st.rel.FieldName()] = arr
		} else if len(st.targets) == 1 {
			out[st.rel.FieldName()] = maps.Clone(st.targets[0])
		}
	}

	return RawInstance{Properties: out}, nil
}

// record keeps issue for Build, with the call that drew it.
func (b *SchemaBuilder) record(callerPC uintptr, issue diagnostic.Issue) {
	b.faults = append(b.faults, buildFault{issue: issue, callerPC: callerPC})
}

// otherKind is the E_UNKNOWN_FIELD for a name the type declares as the other kind of member.
func (b *SchemaBuilder) otherKind(name, why string) diagnostic.Issue {
	issue := diagnostic.NewIssue(diagnostic.Error, E_UNKNOWN_FIELD, diagnostic.QuoteValue(name)+" "+why).
		WithDetails(typeField(b.typeName, name)...)
	return diagnosticbuild.PlaceAt(issue, Provenance{}, path.Root.Key(name)).Build()
}

func (b *SchemaBuilder) resolveRelation(name string) (schema.Relation, bool) {
	return relationByEitherName(b.typ, name)
}
