package cypher_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// Every type with a label gets its key, on both editions, and a type of the entry schema comes before an import's.
func TestConstraints_OneUniquenessConstraintForEachKey(t *testing.T) {
	t.Parallel()
	on := func(name, label, key string) string {
		return "CREATE CONSTRAINT `" + name + "` IF NOT EXISTS FOR (n:`" + label + "`) REQUIRE " + key + " IS UNIQUE"
	}
	for fixture, want := range map[string][]string{
		"abstract_types": {on("abstract_test__Widget_id_code_unique", "abstract_test__Widget", "(n.`id`, n.`code`)")},
		"composite_pk":   {on("composite_test__Record_schema_id_record_id_unique", "composite_test__Record", "(n.`schema_id`, n.`record_id`)")},
		"part_types": {
			on("part_test__LineItem__composed_key_unique", "part_test__LineItem", "n.`_composed_key`"),
			on("part_test__Order_order_id_unique", "part_test__Order", "n.`order_id`"),
		},
		"imports/main": {
			on("main__Person_id_unique", "main__Person", "n.`id`"),
			on("main__Company_id_unique", "main__Company", "n.`id`"),
			on("lib__Place_id_unique", "lib__Place", "n.`id`"),
		},
	} {
		t.Run(fixture, func(t *testing.T) {
			t.Parallel()
			s := loadFixture(t, fixture)
			constraints := constraintsOf(t, cypher.Config{}, s)
			assert.Equal(t, constraints, constraintsOf(t, cypher.Config{Edition: cypher.Community}, s))
			var got []string
			for _, c := range constraints {
				got = append(got, c.Statement)
			}
			assert.Equal(t, want, got)
		})
	}
}

// The server would skip the second constraint of one name. The digest that tells two apart reads the key's
// properties sorted, so the order a key is declared in never renames a deployed constraint.
func TestConstraints_ADigestIgnoresTheKeysOrder(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"b String primary\n\ta String primary", "a String primary\n\tb String primary"} {
		s := loadString(t, "schema \"n\"\n\ntype T {\n\t"+key+"\n}\n\ntype T_b { a String primary }\n\ntype T_a { b String primary }\n")
		constraints := constraintsOf(t, cypher.Config{Edition: cypher.Community}, s)
		var names []string
		for _, c := range constraints {
			names = append(names, c.Name)
		}
		assert.Len(t, slices.Compact(slices.Sorted(slices.Values(names))), 3, "%v", names)
		_, digest, _ := strings.Cut(names[0], "_unique_")
		assert.Equal(t, "345308", digest, "%v", names)
		for _, c := range constraints {
			assert.Contains(t, c.Statement, "CREATE CONSTRAINT `"+c.Name+"` ")
		}
	}
}
