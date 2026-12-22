// Package snapshottest provides test helpers that build, round-trip and compare snapshots.
package snapshottest

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// BuildSnapshot adds the given instances, each validated over s itself, to a fresh graph and returns its
// snapshot. A duplicate primary key is recorded in the snapshot. Any other refusal fails tb.
func BuildSnapshot(tb testing.TB, s schema.Schema, instances ...instance.ValidInstance) graph.Snapshot {
	tb.Helper()
	g := graph.New(s)
	for i, inst := range instances {
		err := g.Add(context.Background(), inst)
		if err == nil {
			continue
		}
		re, ok := errors.AsType[*diagnostic.ResultError](err)
		if !ok {
			tb.Fatalf("BuildSnapshot: instance %d was refused: %v", i, err)
		}
		for issue := range re.Result.Issues() {
			if issue.Code() != graph.E_DUPLICATE_PK {
				tb.Fatalf("BuildSnapshot: instance %d was refused: %v", i, err)
			}
		}
	}
	return g.Snapshot()
}

// AssertRoundTrip marshals snap, unmarshals it against its own schema, and fails tb unless the two are equal
// under [DiffSnapshots].
func AssertRoundTrip(tb testing.TB, snap graph.Snapshot, opts ...snapshot.Option) {
	tb.Helper()
	ctx := context.Background()

	data, err := snapshot.Marshal(ctx, snap, opts...)
	if err != nil {
		tb.Fatalf("AssertRoundTrip: Marshal failed: %v", err)
	}

	loaded, err := snapshot.Unmarshal(ctx, data, snap.Schema())
	if err != nil {
		tb.Fatalf("AssertRoundTrip: Unmarshal failed: %v", err)
	}

	DiffSnapshots(tb, snap, loaded)
}

// AssertDeterministic fails tb unless two marshals of snap with the same options give the same bytes.
func AssertDeterministic(tb testing.TB, snap graph.Snapshot, opts ...snapshot.Option) {
	tb.Helper()
	ctx := context.Background()

	data1, err := snapshot.Marshal(ctx, snap, opts...)
	if err != nil {
		tb.Fatalf("AssertDeterministic: first Marshal failed: %v", err)
	}

	data2, err := snapshot.Marshal(ctx, snap, opts...)
	if err != nil {
		tb.Fatalf("AssertDeterministic: second Marshal failed: %v", err)
	}

	if string(data1) != string(data2) {
		tb.Error("AssertDeterministic: two marshals produced different output")
	}
}

type snapProjection struct {
	Types       []string
	Instances   map[string][]instProjection
	Duplicates  []dupProjection
	Unresolved  []unresProjection
	Attestation *graph.Attestation
}

type instProjection struct {
	TypeName   string
	TypeID     string
	PK         string
	Properties map[string]any
	Edges      []edgeProjection
	Composed   map[string][]instProjection
	Provenance *provProjection
}

// dupProjection carries the conflict, which the rejected instance's own tree cannot show.
type dupProjection struct {
	Instance     instProjection
	ConflictType string
	ConflictKey  string
}

// A nil provProjection means no provenance, and a zero one means empty fields.
type provProjection struct {
	SourceName string
	Path       string
}

type edgeProjection struct {
	Relation   string
	TargetType string
	TargetPK   string
	Properties map[string]any
}

// Without SourceKey, records of two sources of one type compare equal.
type unresProjection struct {
	SourceType string
	SourceKey  string
	Relation   string
	TargetType string
	TargetKey  string
	Required   bool
	Reason     string
	Properties map[string]any
}

// DiffSnapshots fails tb with a (-want +got) diff unless the two snapshots have the same structure. Values
// compare under go-cmp's rules, dynamic type included: an int64 differs from an equal float64, a negative
// zero equals zero, and a type with an Equal method compares by it. A nil list or map equals an empty one.
func DiffSnapshots(tb testing.TB, want, got graph.Snapshot) {
	tb.Helper()
	if d := cmp.Diff(project(want), project(got), cmpopts.EquateEmpty()); d != "" {
		tb.Errorf("snapshots differ (-want +got):\n%s", d)
	}
}

func project(s graph.Snapshot) snapProjection {
	ids := s.Types()
	p := snapProjection{
		Types:       make([]string, 0, len(ids)),
		Instances:   make(map[string][]instProjection, len(ids)),
		Attestation: s.Attestation(),
	}
	for _, typeID := range ids {
		key := typeID.String()
		p.Types = append(p.Types, key)
		for inst := range s.InstancesOf(typeID) {
			ip := projectInstanceTree(inst)
			for e := range s.EdgesFrom(inst) {
				ip.Edges = append(ip.Edges, edgeProjection{
					Relation:   e.Relation(),
					TargetType: e.Target().TypeID().String(),
					TargetPK:   e.Target().PrimaryKey().String(),
					Properties: e.Properties().Clone(),
				})
			}
			p.Instances[key] = append(p.Instances[key], ip)
		}
	}
	for d := range s.Duplicates() {
		dp := dupProjection{
			Instance:     projectInstanceTree(d.Instance()),
			ConflictType: d.Conflict().TypeID().String(),
			ConflictKey:  d.Conflict().PrimaryKey().String(),
		}
		p.Duplicates = append(p.Duplicates, dp)
	}
	for u := range s.Unresolved() {
		p.Unresolved = append(p.Unresolved, unresProjection{
			SourceType: u.Source().TypeID().String(),
			SourceKey:  u.Source().PrimaryKey().String(),
			Relation:   u.Relation(),
			TargetType: u.TargetType().String(),
			TargetKey:  u.TargetKey(),
			Required:   u.Required(),
			Reason:     u.Reason().String(),
			Properties: u.Properties().Clone(),
		})
	}
	return p
}

// The caller appends the edges, which a composed child cannot carry.
func projectInstanceTree(inst graph.Instance) instProjection {
	ip := instProjection{
		TypeName:   inst.TypeName(),
		TypeID:     inst.TypeID().String(),
		PK:         inst.PrimaryKey().String(),
		Properties: inst.Properties().Clone(),
	}
	if rels := inst.ComposedRelations(); len(rels) > 0 {
		ip.Composed = make(map[string][]instProjection, len(rels))
		for _, rel := range rels {
			for child := range inst.Composed(rel) {
				ip.Composed[rel] = append(ip.Composed[rel], projectInstanceTree(child))
			}
		}
	}
	if prov := inst.Provenance(); !prov.IsZero() {
		ip.Provenance = &provProjection{
			SourceName: prov.SourceName(),
			Path:       prov.Path().String(),
		}
	}
	return ip
}
