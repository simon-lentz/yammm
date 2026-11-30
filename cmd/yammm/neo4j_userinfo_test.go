package main

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
)

// TestNeo4jDiff_AURIWithUserinfoIsRefused holds a --uri that holds an "@",
// the mark of a user name or password, to a usage error before any read whose
// message never quotes the URI: the credentials go through --username and
// --password. A password that ends the authority early ("/", "?", "#"), a URI
// with no "//", one whose authority a stray "/" empties and one that does not
// parse are refused alike.
func TestNeo4jDiff_AURIWithUserinfoIsRefused(t *testing.T) {
	for _, uri := range []string{
		"bolt://neo4j:s3cret@localhost:7687",
		"neo4j://s3cret@localhost",
		"bolt://neo4j:s3cret@localhost:7687/db?x=1#f",
		"bolt://neo4j:s3cret@local%zzhost",
		"bolt://neo4j:pa/s3cret@localhost",
		"neo4j://neo4j:pa?s3cret@localhost",
		"neo4j://neo4j:pa#s3cret@localhost",
		"bolt:neo4j:s3cret@localhost:7687",
		"neo4j:s3cret@localhost:7687",
		"neo4j:///neo4j:s3cret@localhost:7687",
		"bolt+unix:///neo4j:s3cret@/tmp/sock",
		"bolt+unix:/neo4j:s3cret@/tmp/sock",
	} {
		code, stdout, stderr := runCLI(t, "neo4j", "diff", "--uri", uri, "testdata/missing.yammm")
		if code != cli.ExitUsage {
			t.Errorf("%s: exit %d, want %d:\n%s", uri, code, cli.ExitUsage, stderr)
		}
		if strings.Contains(stdout+stderr, "s3cret") {
			t.Errorf("%s: the output quotes the credentials:\n%s%s", uri, stdout, stderr)
		}
		if !strings.Contains(stderr, "--username and --password") {
			t.Errorf("%s: the refusal must name the flags that carry credentials:\n%s", uri, stderr)
		}
	}
	if _, _, stderr := runCLI(t, "neo4j", "diff", "--uri", "bolt://localhost:1", "testdata/missing.yammm"); strings.Contains(stderr, "--username and --password") {
		t.Errorf("a URI with no \"@\" was refused as userinfo:\n%s", stderr)
	}
}
