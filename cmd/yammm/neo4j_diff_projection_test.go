package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
	"github.com/simon-lentz/yammm/neo4j"
)

func TestUntypedRemoteObjects_CountsOnlyMissingTypes(t *testing.T) {
	t.Parallel()

	constraints := []neo4j.RemoteConstraint{
		{Name: "ok", Type: "UNIQUENESS"},
		{Name: "missing"},                         // the column did not arrive
		{Name: "also-missing", Type: ""},          // explicit, same thing
		{Name: "unrecognised", Type: "SOMETHING"}, // a value change, not this failure
	}

	got := untypedRemoteObjects(len(constraints), func(i int) string { return constraints[i].Type })
	if got != 2 {
		t.Errorf("untypedRemoteObjects = %d; want 2 — only an ABSENT type counts, an unrecognised one is a different failure", got)
	}
}

func TestUntypedRemoteObjects_HealthyRecordsCountZero(t *testing.T) {
	t.Parallel()

	// Every type a current server reports for an index. None is a projection failure.
	indexes := []neo4j.RemoteIndex{
		{Name: "a", Type: "RANGE"},
		{Name: "b", Type: "VECTOR"},
		{Name: "c", Type: "TEXT"},
		{Name: "d", Type: "POINT"},
		{Name: "e", Type: "FULLTEXT"},
		{Name: "f", Type: "LOOKUP"},
	}

	if got := untypedRemoteObjects(len(indexes), func(i int) string { return indexes[i].Type }); got != 0 {
		t.Errorf("untypedRemoteObjects = %d; want 0 — an undeclarable kind is not an unreadable projection", got)
	}
}

// A database not yet provisioned has no rows.
func TestUntypedRemoteObjects_EmptyResultIsNotAFailure(t *testing.T) {
	t.Parallel()

	if got := untypedRemoteObjects(0, func(int) string { return "" }); got != 0 {
		t.Errorf("untypedRemoteObjects on an empty set = %d; want 0", got)
	}
}

func TestUnreadableProjection_NamesTheQueryAndTheCost(t *testing.T) {
	t.Parallel()

	err := unreadableProjection(2, 5, "constraint", "SHOW CONSTRAINTS")

	if got := cli.ExitForError(err); got != cli.ExitRuntime {
		t.Errorf("exit code = %d; want %d — a comparison that never ran must not report success", got, cli.ExitRuntime)
	}
	for _, want := range []string{"2 of 5", "constraint", "SHOW CONSTRAINTS", "type", "unclassifiable"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message does not mention %q:\n%s", want, err.Error())
		}
	}
}

func TestUnreadableProjection_ReportsEachLineSeparately(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	cli.ReportError(&buf, unreadableProjection(2, 5, "index", "SHOW INDEXES"))

	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d line(s), want 2:\n%s", len(lines), buf.String())
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, "error: ") {
			t.Errorf("line does not carry the error prefix: %q", line)
		}
	}
}
