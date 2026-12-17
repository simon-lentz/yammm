package schema_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// A rejecting case alone leaves the boundary free to move, so each bound has an accepting case too.
func TestVectorDimensionCaps_ArePinned(t *testing.T) {
	tests := []struct {
		name string
		dims string
		want string
	}{
		{name: "at the minimum", dims: "1"},
		{name: "at the maximum", dims: "65536"},
		{
			name: "below the minimum",
			dims: "0",
			want: "vector dimensions must be at least 1 (got 0)",
		},
		{
			name: "above the maximum",
			dims: "65537",
			want: "vector dimensions exceed maximum of 65536 (got 65537)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf("schema \"s\"\ntype T {\n\tid String primary\n\tv Vector[%s]\n}\n", tc.dims)
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(context.Background(), src, "v.yammm", schema.WithWarnings(warn))
			})

			var got []string
			for iss := range res.Issues() {
				if iss.Code() == diag.E_INVALID_CONSTRAINT {
					got = append(got, iss.Message())
				}
			}
			if tc.want == "" {
				if len(got) != 0 {
					t.Errorf("Vector[%s] reported %v, want no constraint diagnostic", tc.dims, got)
				}
				return
			}
			if len(got) != 1 || got[0] != tc.want {
				t.Errorf("Vector[%s] reported %v, want exactly %q", tc.dims, got, tc.want)
			}
		})
	}
}
