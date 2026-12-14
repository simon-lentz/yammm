package schema_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
)

// TestLoad_ACycleWithholdsOnlyWhatAnEditCanDecide judges the cycle-pair rule
// against its own ground over every small schema of one shape: a cycle of two
// or three types A, B, C, each extending the next, optionally D or E, and
// declaring nothing or one of two rival definitions; outside types D and E
// declaring one each; T extending a set holding a member. T reports a conflict
// under the cycle only when it reports it under every edit that removes one of
// the cycle's references. For properties and relations it reports exactly
// then; for invariants, whose own declaration replaces an inherited one, it may
// withhold a pair every edit leaves, never the other way.
func TestLoad_ACycleWithholdsOnlyWhatAnEditCanDecide(t *testing.T) {
	raceskip.Skip(t)
	t.Parallel()
	kinds := []struct {
		name  string
		code  diag.Code
		decl  [3]string
		pre   string
		exact bool
	}{
		{"properties", diag.E_PROPERTY_CONFLICT, [3]string{"", "x Integer", "x String"}, "", true},
		{"invariants", diag.E_INVARIANT_CONFLICT, [3]string{"", `n Integer ! "m" n > 1`, `n Integer ! "m" n > 2`}, "", false},
		{"relations", diag.E_RELATION_COLLISION, [3]string{"", "--> R (one) X", "--> R (one) Y"}, "type X { id String primary }\ntype Y { id String primary }\n", true},
	}
	for _, n := range []int{2, 3} {
		for _, k := range kinds {
			t.Run(fmt.Sprintf("%s in a cycle of %d", k.name, n), func(t *testing.T) {
				t.Parallel()
				reports := func(src string) bool {
					_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
						return schema.LoadString(t.Context(), src, "cycle.yammm", schema.WithWarnings(warn))
					})
					for issue := range res.Issues() {
						if issue.Code() == k.code && strings.Contains(issue.Message(), `type "T"`) {
							return true
						}
					}
					return false
				}
				names := []string{"A", "B", "C"}[:n]
				source := func(drop int, extra, decl []int, dd, ed int, below []string) string {
					var sb strings.Builder
					fmt.Fprintf(&sb, "schema \"s\"\n%sabstract type D { %s }\nabstract type E { %s }\n", k.pre, k.decl[dd], k.decl[ed])
					for i, name := range names {
						var supers []string
						if i != drop {
							supers = append(supers, names[(i+1)%n])
						}
						if e := []string{"", "D", "E"}[extra[i]]; e != "" {
							supers = append(supers, e)
						}
						clause := ""
						if len(supers) > 0 {
							clause = " extends " + strings.Join(supers, ", ")
						}
						fmt.Fprintf(&sb, "abstract type %s%s { %s }\n", name, clause, k.decl[decl[i]])
					}
					fmt.Fprintf(&sb, "abstract type T extends %s { }\n", strings.Join(below, ", "))
					return sb.String()
				}
				// Two-type cycles take every combination; three-type cycles fix the
				// outside definitions apart and leave E out of the members' clauses.
				extras, outside := 3, [][2]int{{1, 1}, {1, 2}, {2, 1}, {2, 2}}
				if n == 3 {
					extras, outside = 2, [][2]int{{1, 2}}
				}
				candidates := append(slices.Clone(names), "D", "E")
				extra, decl := make([]int, n), make([]int, n)
				var walk func(i int)
				walk = func(i int) {
					if i < n {
						for e := range extras {
							for d := range 3 {
								extra[i], decl[i] = e, d
								walk(i + 1)
							}
						}
						return
					}
					for mask := 1; mask < 1<<len(candidates); mask++ {
						if mask&(1<<n-1) == 0 {
							continue
						}
						var below []string
						for j, c := range candidates {
							if mask&(1<<j) != 0 {
								below = append(below, c)
							}
						}
						for _, o := range outside {
							cyclic := source(-1, extra, decl, o[0], o[1], below)
							every := true
							for drop := range n {
								every = every && reports(source(drop, extra, decl, o[0], o[1], below))
							}
							switch got := reports(cyclic); {
							case got && !every:
								t.Fatalf("T reports a conflict an edit of the cycle removes:\n%s", cyclic)
							case !got && every && k.exact:
								t.Fatalf("T withholds a conflict every edit of the cycle leaves:\n%s", cyclic)
							}
						}
					}
				}
				walk(0)
			})
		}
	}
}
