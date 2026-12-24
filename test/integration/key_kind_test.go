//go:build neo4j_integration

package integration

import (
	"context"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// answer runs one statement and returns the server's refusal, or nil.
func answer(t *testing.T, ctx context.Context, stmt string) error {
	t.Helper()
	_, err := neo4jdriver.ExecuteQuery(ctx, driver(t), stmt, nil, neo4jdriver.EagerResultTransformer)
	return err
}

// wantAnswer fails unless the server accepted stmt (code empty) or refused it with an error naming code.
func wantAnswer(t *testing.T, ctx context.Context, stmt, code string) {
	t.Helper()
	err := answer(t, ctx, stmt)
	if code == "" {
		require.NoError(t, err, stmt)
	} else {
		require.ErrorContains(t, err, code, stmt)
	}
}

// The server refuses a UNIQUE and a NODE KEY over one label only in the same property order.
func TestKeyConstraintBesideTheOtherKind_ServerResponse(t *testing.T) {
	ctx := context.Background()
	driver(t)
	requireEnterprise(t, ctx)
	t.Cleanup(func() { dropAll(t, ctx) })

	const (
		uniqueX     = "CREATE CONSTRAINT u IF NOT EXISTS FOR (n:A) REQUIRE n.x IS UNIQUE"
		nodeKeyX    = "CREATE CONSTRAINT k IF NOT EXISTS FOR (n:A) REQUIRE n.x IS NODE KEY"
		uniqueXY    = "CREATE CONSTRAINT u IF NOT EXISTS FOR (n:A) REQUIRE (n.x, n.y) IS UNIQUE"
		nodeKeyXY   = "CREATE CONSTRAINT k IF NOT EXISTS FOR (n:A) REQUIRE (n.x, n.y) IS NODE KEY"
		nodeKeyYX   = "CREATE CONSTRAINT k IF NOT EXISTS FOR (n:A) REQUIRE (n.y, n.x) IS NODE KEY"
		uniqueYX    = "CREATE CONSTRAINT u IF NOT EXISTS FOR (n:A) REQUIRE (n.y, n.x) IS UNIQUE"
		refusedHere = "ConstraintAlreadyExists"
	)
	for _, tc := range []struct {
		name, holder, statement, wantCode string
	}{
		{"NODE KEY beside a UNIQUE", uniqueX, nodeKeyX, refusedHere},
		{"UNIQUE beside a NODE KEY", nodeKeyX, uniqueX, refusedHere},
		{"a composite NODE KEY beside a UNIQUE in the same order", uniqueXY, nodeKeyXY, refusedHere},
		{"a composite UNIQUE beside a NODE KEY in the same order", nodeKeyXY, uniqueXY, refusedHere},
		{"a composite NODE KEY beside a UNIQUE in the reversed order", uniqueXY, nodeKeyYX, ""},
		{"a composite UNIQUE beside a NODE KEY in the reversed order", nodeKeyXY, uniqueYX, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dropAll(t, ctx)
			wantAnswer(t, ctx, tc.holder, "")
			wantAnswer(t, ctx, tc.statement, tc.wantCode)
		})
	}
}

// An index over a primary key creates nothing after the key's constraint, and makes the server refuse the
// constraint before it. The package docs state the apply order from these rows.
func TestIndexOverAKeyConstraint_ApplyOrder(t *testing.T) {
	ctx := context.Background()
	driver(t)
	t.Cleanup(func() { dropAll(t, ctx) })

	const index = "CREATE INDEX ord_idx IF NOT EXISTS FOR (n:A) ON (n.x)"
	for _, tc := range []struct {
		name, constraint string
		enterprise       bool
	}{
		{"UNIQUE", "CREATE CONSTRAINT ord_key IF NOT EXISTS FOR (n:A) REQUIRE n.x IS UNIQUE", false},
		{"NODE KEY", "CREATE CONSTRAINT ord_key IF NOT EXISTS FOR (n:A) REQUIRE n.x IS NODE KEY", true},
	} {
		t.Run(tc.name+", the constraint first", func(t *testing.T) {
			if tc.enterprise {
				requireEnterprise(t, ctx)
			}
			dropAll(t, ctx)
			wantAnswer(t, ctx, tc.constraint, "")
			wantAnswer(t, ctx, index, "")
			for _, rec := range query(t, ctx, "SHOW INDEXES YIELD name") {
				assert.NotEqual(t, "ord_idx", rec["name"], "the server created ord_idx beside the constraint's backing index")
			}
		})
		t.Run(tc.name+", the index first", func(t *testing.T) {
			if tc.enterprise {
				requireEnterprise(t, ctx)
			}
			dropAll(t, ctx)
			wantAnswer(t, ctx, index, "")
			wantAnswer(t, ctx, tc.constraint, "IndexAlreadyExists")
		})
	}
}
