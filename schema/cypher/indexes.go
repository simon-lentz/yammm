package cypher

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/schema"
)

// IndexKind is a kind of Neo4j index a schema can declare. The zero IndexKind names no kind.
type IndexKind int

const (
	IndexRange IndexKind = iota + 1
	IndexVector
	IndexFulltext
)

// Index is one Neo4j index that [Config.Indexes] returns, derived from a schema's @index, @@index, @vector,
// @fulltext and @@fulltext annotations.
type Index struct {
	// Name holds a digest suffix when two indexes would otherwise share a name, so it cannot be rebuilt from
	// the label and the properties.
	Name             string
	Kind             IndexKind
	Label            string
	Properties       []string // In declared order, which is significant for composites
	VectorDimensions int      // 0 for range and fulltext indexes
	VectorSimilarity string   // "cosine" or "euclidean"; empty for range and fulltext indexes
	Statement        string
}

// String returns the kind's Neo4j type name, and IndexKind(n) for any other value.
func (k IndexKind) String() string {
	if s := indexKindToRemoteType(k); s != mapping.UnknownRemoteType {
		return s
	}
	return fmt.Sprintf("IndexKind(%d)", int(k))
}

// Indexes generates the Neo4j index statements for s's index annotations, in a deterministic order, on every
// edition. A refused schema returns nil beside a *[diag.ResultError]. It panics on a zero s.
func (c Config) Indexes(s schema.Schema) ([]Index, error) {
	if s.IsZero() {
		panic("cypher.Config.Indexes: zero Schema")
	}
	if err := c.check("cypher.Config.Indexes"); err != nil {
		return nil, err
	}
	if err := c.CheckIdentifiers(s); err != nil {
		return nil, err
	}
	collector := diag.NewCollector(diag.NoLimit)

	// Schema-scoped, so one bad annotation on a mixin draws one issue rather than one per subtype.
	reported := make(reportedTargets)

	var indexes []Index
	for t, label := range c.labels().LabeledTypes(s) {
		indexes = append(indexes, indexesForType(s, t, label, collector, reported)...)
	}

	disambiguateIndexNames(indexes)
	for i := range indexes {
		indexes[i].Statement = renderIndexStatement(indexes[i])
	}

	if err := collector.Err(); err != nil {
		return nil, err
	}
	return indexes, nil
}

// indexesForType generates one type's indexes: range, vector and fulltext in property order, then type-level
// annotations in their own order. Two declarations of one index, as @index and a one-property @@index, emit
// it once.
func indexesForType(s schema.Schema, t schema.Type, label string, collector *diag.Collector, reported reportedTargets) []Index {
	var indexes []Index
	emitted := make(map[string]bool)
	add := func(idx Index) {
		key := desiredIndexKey(idx)
		if emitted[key] {
			return
		}
		emitted[key] = true
		indexes = append(indexes, idx)
	}

	var vectorIndexes, fulltextIndexes []Index
	for prop := range t.AllProperties() {
		if ann, ok := prop.Annotation("index"); ok {
			if validScalarTarget(s, t, prop, ann, collector, reported) {
				add(rangeIndex(label, []string{prop.Name()}))
			}
		}
		if ann, ok := prop.Annotation("fulltext"); ok {
			if validFulltextTarget(s, t, prop, ann, collector, reported) {
				fulltextIndexes = append(fulltextIndexes,
					fulltextIndex(label, []string{prop.Name()}))
			}
		}
		ann, ok := prop.Annotation("vector")
		if !ok {
			continue
		}
		vc, isVector := schema.ResolveAlias(prop.Constraint()).(schema.VectorConstraint)
		if !validVectorTarget(s, t, prop, ann, vc, isVector, collector, reported) {
			continue
		}
		vectorIndexes = append(vectorIndexes,
			vectorIndex(label, prop.Name(), vc.Dimension(), ann.Args()[0].Text()))
	}
	for _, idx := range vectorIndexes {
		add(idx)
	}
	for _, idx := range fulltextIndexes {
		add(idx)
	}

	for ann := range t.AllAnnotations() {
		isFulltext := ann.Name() == "fulltext"
		if ann.Name() != "index" && !isFulltext {
			continue
		}
		args := ann.Args()
		props := make([]string, 0, len(args))
		valid := true
		for _, arg := range args {
			prop, ok := t.Property(arg.Text())
			if !ok {
				reportIndexTarget(collector, reported,
					indexTargetRef{ann: ann, name: arg.Text(), code: E_NEO4J_UNKNOWN_PROPERTY},
					ann, E_NEO4J_UNKNOWN_PROPERTY, targetScope(s, t, schema.Property{}),
					fmt.Sprintf("index annotation names unknown property %q", arg.Text()),
					"property not declared on the annotated type or any resolved ancestor")
				valid = false
				continue
			}
			var memberValid bool
			if isFulltext {
				memberValid = validFulltextTarget(s, t, prop, ann, collector, reported)
			} else {
				memberValid = validScalarTarget(s, t, prop, ann, collector, reported)
			}
			if !memberValid {
				valid = false
				continue
			}
			props = append(props, arg.Text())
		}
		if !valid || len(props) == 0 {
			continue
		}
		if isFulltext {
			add(fulltextIndex(label, props))
		} else {
			add(rangeIndex(label, props))
		}
	}

	return indexes
}

// reportedTargets holds each index issue already reported. Its key is the annotation, which every heir of a
// mixin shares, so one mistake draws one issue.
type reportedTargets map[indexTargetRef]bool

type indexTargetRef struct {
	ann  schema.Annotation
	name string
	// code keeps two problems of one subject apart: an @@index on a mixin can name an unknown property on one
	// heir and an ineligible one on another.
	code diag.Code
}

// reportIndexTarget collects one issue per subject, at the annotation's span.
func reportIndexTarget(
	collector *diag.Collector, reported reportedTargets,
	ref indexTargetRef, ann schema.Annotation,
	code diag.Code, subj targetSubject, msg, detail string,
) {
	if reported[ref] {
		return
	}
	reported[ref] = true
	b := diag.NewIssue(diag.Error, code, msg).
		WithSpan(ann.Span()).
		WithDetail(diag.DetailKeyFormat, "neo4j").
		WithDetail(diag.DetailKeyProperty, ref.name).
		WithDetail(diag.DetailKeyDetail, detail)
	if subj.TypeName != "" {
		b = b.WithDetail(diag.DetailKeyType, subj.TypeName)
	}
	if subj.Relation != "" {
		b = b.WithDetail(diag.DetailKeyRelation, subj.Relation)
	}
	collector.Collect(b.Build())
}

// targetScope names the scope that declares prop, or t when prop is zero. An issue is reported once for every
// heir, so naming the heir the walk reached first would blame a type that may declare nothing involved.
func targetScope(s schema.Schema, t schema.Type, prop schema.Property) targetSubject {
	if prop.IsZero() {
		return targetSubject{TypeName: schema.TagForm(s, t.ID())}
	}
	scope := prop.Origin().DeclaringScope()
	if scope.Kind() == schema.ScopeRelation {
		return targetSubject{Relation: scope.RelationName()}
	}
	return targetSubject{TypeName: schema.TagForm(s, scope.TypeID())}
}

// targetSubject is the type or the relation an index target issue is attributed to.
type targetSubject struct {
	TypeName string
	Relation string
}

// validScalarTarget reports whether @index or @@index can target prop. A load refuses such a target, so only
// a defect in that rule reaches the report.
func validScalarTarget(s schema.Schema, t schema.Type, prop schema.Property, ann schema.Annotation,
	collector *diag.Collector, reported reportedTargets,
) bool {
	if indexableScalar(prop.Constraint()) {
		return true
	}
	reportIndexTarget(collector, reported,
		indexTargetRef{ann: ann, name: prop.Name(), code: E_NEO4J_INVALID_INDEX_TARGET},
		ann, E_NEO4J_INVALID_INDEX_TARGET, targetScope(s, t, prop),
		fmt.Sprintf("index annotation names property %q, which is not an indexable scalar", prop.Name()),
		"a range index requires a scalar property")
	return false
}

// validVectorTarget reports whether @vector can target prop, whose resolved constraint is vc. A load refuses
// what it refuses, as [validScalarTarget] says.
func validVectorTarget(s schema.Schema, t schema.Type, prop schema.Property, ann schema.Annotation,
	vc schema.VectorConstraint, isVector bool,
	collector *diag.Collector, reported reportedTargets,
) bool {
	report := func(msg, detail string) bool {
		reportIndexTarget(collector, reported,
			indexTargetRef{ann: ann, name: prop.Name(), code: E_NEO4J_INVALID_INDEX_TARGET},
			ann, E_NEO4J_INVALID_INDEX_TARGET, targetScope(s, t, prop), msg, detail)
		return false
	}
	if !isVector {
		return report(
			fmt.Sprintf("@vector names property %q, which is not a Vector", prop.Name()),
			"a vector index requires a Vector property",
		)
	}
	if d := vc.Dimension(); d <= 0 || d > parse.MaxIndexedVectorDimensions {
		return report(
			fmt.Sprintf("@vector names property %q with dimension %d", prop.Name(), d),
			fmt.Sprintf("a vector index takes a dimension from 1 to %d; Neo4j rejects the CREATE VECTOR INDEX statement otherwise", parse.MaxIndexedVectorDimensions),
		)
	}
	return true
}

// validFulltextTarget reports whether @fulltext or @@fulltext can target prop. A load refuses what it
// refuses, as [validScalarTarget] says.
func validFulltextTarget(s schema.Schema, t schema.Type, prop schema.Property, ann schema.Annotation,
	collector *diag.Collector, reported reportedTargets,
) bool {
	if fulltextEligibleScalar(prop.Constraint()) {
		return true
	}
	reportIndexTarget(collector, reported,
		indexTargetRef{ann: ann, name: prop.Name(), code: E_NEO4J_INVALID_INDEX_TARGET},
		ann, E_NEO4J_INVALID_INDEX_TARGET, targetScope(s, t, prop),
		fmt.Sprintf("fulltext annotation names property %q, which is not a text property", prop.Name()),
		"a fulltext index requires a String, Pattern, or Enum property")
	return false
}

// fulltextEligibleScalar mirrors the loader's @fulltext and @@fulltext eligibility rule.
func fulltextEligibleScalar(c schema.Constraint) bool {
	if c == nil {
		return false
	}
	//exhaustive:enforce
	switch schema.ResolveAlias(c).Kind() {
	case schema.KindString, schema.KindPattern, schema.KindEnum:
		return true
	case schema.KindUUID, schema.KindInteger, schema.KindFloat, schema.KindBoolean,
		schema.KindDate, schema.KindTimestamp, schema.KindVector, schema.KindList,
		schema.KindAlias:
		return false
	default:
		return false
	}
}

// indexableScalar mirrors the loader's @index and @@index eligibility rule.
func indexableScalar(c schema.Constraint) bool {
	if c == nil {
		return false
	}
	//exhaustive:enforce
	switch schema.ResolveAlias(c).Kind() {
	case schema.KindString, schema.KindUUID, schema.KindEnum, schema.KindPattern,
		schema.KindInteger, schema.KindFloat, schema.KindBoolean,
		schema.KindDate, schema.KindTimestamp:
		return true
	case schema.KindVector, schema.KindList, schema.KindAlias:
		return false
	default:
		return false
	}
}

// rangeIndex leaves Statement to [renderIndexStatement], which runs once [disambiguateIndexNames] settles the
// name.
func rangeIndex(label string, props []string) Index {
	return Index{
		Name:       indexName(label, props, IndexRange),
		Kind:       IndexRange,
		Label:      label,
		Properties: props,
	}
}

func fulltextIndex(label string, props []string) Index {
	return Index{
		Name:       indexName(label, props, IndexFulltext),
		Kind:       IndexFulltext,
		Label:      label,
		Properties: props,
	}
}

func vectorIndex(label, prop string, dimension int, similarity string) Index {
	return Index{
		Name:             indexName(label, []string{prop}, IndexVector),
		Kind:             IndexVector,
		Label:            label,
		Properties:       []string{prop},
		VectorDimensions: dimension,
		VectorSimilarity: similarity,
	}
}

func renderIndexStatement(idx Index) string {
	name, label := mapping.QuoteIdentifier(idx.Name), mapping.QuoteIdentifier(idx.Label)
	if idx.Kind == IndexVector {
		return fmt.Sprintf(
			"CREATE VECTOR INDEX %s IF NOT EXISTS FOR (n:%s) ON (%s) "+
				"OPTIONS {indexConfig: {`vector.dimensions`: %d, `vector.similarity_function`: '%s'}}",
			name, label, nodeProperty(idx.Properties[0]), idx.VectorDimensions, idx.VectorSimilarity,
		)
	}
	refs := make([]string, len(idx.Properties))
	for i, p := range idx.Properties {
		refs[i] = nodeProperty(p)
	}
	if idx.Kind == IndexFulltext {
		return fmt.Sprintf("CREATE FULLTEXT INDEX %s IF NOT EXISTS FOR (n:%s) ON EACH [%s]",
			name, label, strings.Join(refs, ", "))
	}
	return fmt.Sprintf("CREATE INDEX %s IF NOT EXISTS FOR (n:%s) ON (%s)",
		name, label, strings.Join(refs, ", "))
}

func indexName(label string, props []string, kind IndexKind) string {
	joined := label + "_" + strings.Join(props, "_")
	//exhaustive:enforce
	switch kind {
	case IndexRange:
		return joined + "_idx"
	case IndexVector:
		return joined + "_vector_idx"
	case IndexFulltext:
		return joined + "_fulltext_idx"
	default:
		return joined + "_idx"
	}
}

// disambiguateIndexNames adds a digest of its identity to each name two indexes share, as @@index(a, b_c) and
// @@index(a_b, c) do, and to each name over [maxNameBytes]. IF NOT EXISTS would otherwise make the server skip
// the second of two.
func disambiguateIndexNames(indexes []Index) {
	counts := make(map[string]int, len(indexes))
	for _, idx := range indexes {
		counts[idx.Name]++
	}
	// Reserved, so a suffixed name cannot land on a name that keeps its own.
	taken := make(map[string]bool, len(indexes))
	for _, idx := range indexes {
		if keepsName(idx.Name, counts) {
			taken[idx.Name] = true
		}
	}
	for i, idx := range indexes {
		if keepsName(idx.Name, counts) {
			continue
		}
		indexes[i].Name = uniqueDigestName(idx.Name, desiredIndexKey(idx), taken)
		taken[indexes[i].Name] = true
	}
}

// maxNameBytes bounds a derived constraint or index name.
const maxNameBytes = 8000

// keepsName reports whether a derived name is used as it is: no other derived name shares it, and it fits.
func keepsName(name string, counts map[string]int) bool {
	return counts[name] < 2 && len(name) <= maxNameBytes
}

// uniqueDigestName appends the shortest prefix of a digest over identity that is not already taken. A base
// that would take the name past [maxNameBytes] is cut first.
func uniqueDigestName(base, identity string, taken map[string]bool) string {
	sum := sha256.Sum256([]byte(identity))
	if room := maxNameBytes - 1 - 2*len(sum); len(base) > room {
		base = base[:room]
	}
	for n := 3; n <= len(sum); n++ {
		candidate := base + "_" + hex.EncodeToString(sum[:n])
		if !taken[candidate] {
			return candidate
		}
	}
	// Unreachable unless two identities share all 256 bits.
	return base + "_" + hex.EncodeToString(sum[:])
}

func desiredIndexKey(idx Index) string {
	return mapping.IndexKey(idx.Label, indexKindToRemoteType(idx.Kind), idx.Properties)
}

func indexKindToRemoteType(kind IndexKind) string {
	//exhaustive:enforce
	switch kind {
	case IndexRange:
		return mapping.Range
	case IndexVector:
		return mapping.Vector
	case IndexFulltext:
		return mapping.Fulltext
	default:
		return mapping.UnknownRemoteType
	}
}
