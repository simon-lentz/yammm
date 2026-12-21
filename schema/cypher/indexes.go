package cypher

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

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
	//exhaustive:enforce
	switch k {
	case IndexRange:
		return "RANGE"
	case IndexVector:
		return "VECTOR"
	case IndexFulltext:
		return "FULLTEXT"
	default:
		return fmt.Sprintf("IndexKind(%d)", int(k))
	}
}

// Indexes generates the Neo4j index statements for s's index annotations, in a deterministic order, on every
// edition. A refused schema returns nil beside a *[diagnostic.ResultError]. It panics on a zero s.
func (c Config) Indexes(s schema.Schema) ([]Index, error) {
	if s.IsZero() {
		panic("cypher.Config.Indexes: zero Schema")
	}
	if err := c.Check(); err != nil {
		return nil, fmt.Errorf("cypher.Config.Indexes: %w", err)
	}
	if err := c.CheckIdentifiers(s); err != nil {
		return nil, err
	}

	var indexes []Index
	for t, label := range c.Labels(s) {
		indexes = append(indexes, indexesForType(t, label)...)
	}

	disambiguateIndexNames(indexes)
	for i := range indexes {
		indexes[i].Statement = renderIndexStatement(indexes[i])
	}
	return indexes, nil
}

// indexesForType generates one type's indexes: range, vector and fulltext in property order, then type-level
// annotations in their own order. Two declarations of one index, as @index and a one-property @@index, emit
// it once.
func indexesForType(t schema.Type, label string) []Index {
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
		if _, ok := prop.Annotation("index"); ok {
			add(rangeIndex(label, []string{prop.Name()}))
		}
		if _, ok := prop.Annotation("fulltext"); ok {
			fulltextIndexes = append(fulltextIndexes, fulltextIndex(label, []string{prop.Name()}))
		}
		if ann, ok := prop.Annotation("vector"); ok {
			vc := schema.ResolveAlias(prop.Constraint()).(schema.VectorConstraint) //nolint:errcheck // a load refuses @vector on any other kind
			vectorIndexes = append(vectorIndexes,
				vectorIndex(label, prop.Name(), vc.Dimension(), ann.Args()[0].Text()))
		}
	}
	for _, idx := range vectorIndexes {
		add(idx)
	}
	for _, idx := range fulltextIndexes {
		add(idx)
	}

	for ann := range t.AllAnnotations() {
		var props []string
		for _, arg := range ann.Args() {
			props = append(props, arg.Text())
		}
		switch ann.Name() {
		case "index":
			add(rangeIndex(label, props))
		case "fulltext":
			add(fulltextIndex(label, props))
		}
	}
	return indexes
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
	name, label := QuoteIdentifier(idx.Name), QuoteIdentifier(idx.Label)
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
	var suffix string
	//exhaustive:enforce
	switch kind {
	case IndexRange:
		suffix = "idx"
	case IndexVector:
		suffix = "vector_idx"
	case IndexFulltext:
		suffix = "fulltext_idx"
	}
	return label + "_" + strings.Join(props, "_") + "_" + suffix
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
	digest := hex.EncodeToString(sum[:])
	n := 6
	for n < len(digest) && taken[base+"_"+digest[:n]] {
		n += 2
	}
	return base + "_" + digest[:n]
}

// desiredIndexKey keeps the property order, which is significant in a composite index.
func desiredIndexKey(idx Index) string {
	return identityKey(idx.Label, idx.Kind.String(), idx.Properties)
}

// identityKey encodes each segment after its byte length, so no two objects share a key. A colliding name's
// digest is taken over these bytes, so a change to them renames deployed constraints and indexes.
func identityKey(labelOrType, kind string, properties []string) string {
	var b strings.Builder
	for _, s := range append([]string{labelOrType, kind}, properties...) {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
	}
	return b.String()
}
