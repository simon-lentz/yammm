package neo4j_test

import (
	"net"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

const (
	validSchema   = "../testdata/valid.yammm"
	missingSchema = "../testdata/missing.yammm"

	// unreachable names a loopback port that refuses a connection at once. The default port can have a server.
	unreachable = "127.0.0.1:1"
)

// refusedBeforeAnySocket asks the driver and net, not the command, whether a dial for uri fails before net
// creates a socket. The hosts are IP literals, so no name is looked up.
func refusedBeforeAnySocket(t *testing.T, uri string) bool {
	t.Helper()
	driver, err := neo4j.NewDriver(uri, neo4j.BasicAuth("a", "b", ""))
	if err != nil {
		return true
	}
	defer driver.Close(t.Context())
	target := driver.Target()
	network, address := "tcp", target.Host
	if target.Scheme == "bolt+unix" {
		network, address = "unix", target.Path
	}
	sockets := 0
	dialer := net.Dialer{Timeout: 5 * time.Second, Control: func(string, string, syscall.RawConn) error {
		sockets++
		return nil
	}}
	conn, err := dialer.DialContext(t.Context(), network, address)
	if err == nil {
		_ = conn.Close()
		return false
	}
	return sockets == 0
}

// The text of a URI decides, before the schema is read and before any dial.
func TestDiff_RefusesAURINoDialCanUse(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		uri  string
		says string // "" when the driver words it
	}{
		{"no host", "bolt://", "the URI names no host"},
		{"no host, routing scheme", "neo4j://", "the URI names no host"},
		{"no host, a path", "bolt:///db", "the URI names no host"},
		{"an empty port, which the driver joins to its default", "bolt://127.0.0.1:", "the URI's address"},
		{"a port above the range", "bolt://127.0.0.1:99999", "the URI's port"},
		{"a port above the range, IPv6", "bolt://[::1]:65536", "the URI's port"},
		{"a negative port", "bolt://127.0.0.1:-1", ""},
		{"a port that is no number and no service", "bolt://127.0.0.1:notaport", ""},
		{"an unsupported scheme", "bogus://127.0.0.1", ""},
		{"no scheme", "127.0.0.1:7687", ""},
		{"a routing context on a direct scheme", "bolt://127.0.0.1:1?x=y", ""},
		{"a space in the host", "bolt:// x", ""},
		{"an IPv6 literal without brackets", "bolt://::1", ""},
		{"no socket path", "bolt+unix://", "the URI names no socket path"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.True(t, refusedBeforeAnySocket(t, tt.uri), "a dial creates a socket for %q", tt.uri)
			for _, schemaPath := range []string{validSchema, "../testdata/invalid.yammm", missingSchema} {
				r := clitest.Run(t, "neo4j", "diff", "--uri", tt.uri, schemaPath)
				assert.Equal(t, cli.ExitUsage, r.Code)
				assert.Contains(t, r.Stderr, "error: connect to neo4j at "+strconv.Quote(tt.uri)+": "+tt.says)
				assert.Equal(t, 1, strings.Count(r.Stderr, "\n"), "more than the URI is reported:\n%s", r.Stderr)
				assert.Empty(t, r.Stdout)
			}
		})
	}
}

// The schema does not exist, so the command ends before it dials.
func TestDiff_AcceptsAURIADialCanUse(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, uri string }{
		{"a socket path nothing listens at", "bolt+unix:///nonexistent/neo4j.sock"},
		{"nothing listening", "bolt://" + unreachable},
		{"nothing listening, routing scheme", "neo4j://" + unreachable},
		{"an empty host before a port, which dials this host", "bolt://:1"},
		{"the highest port", "bolt://127.0.0.1:65535"},
		{"the default port", "bolt://127.0.0.1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.False(t, refusedBeforeAnySocket(t, tt.uri), "no dial creates a socket for %q", tt.uri)
			r := clitest.Run(t, "neo4j", "diff", "--uri", tt.uri, missingSchema)
			assert.Equal(t, cli.ExitRuntime, r.Code)
			assert.Contains(t, r.Stderr, "E_LOAD_IO_FAILURE")
			assert.NotContains(t, r.Stderr, "connect to neo4j")
		})
	}
}

// Port 0 asks a listener for a free port, so a dial reaches no server.
func TestDiff_RefusesPortZero(t *testing.T) {
	t.Parallel()
	for _, uri := range []string{"bolt://localhost:0", "neo4j://127.0.0.1:00000"} {
		r := clitest.Run(t, "neo4j", "diff", "--uri", uri, validSchema)
		assert.Equal(t, cli.ExitUsage, r.Code)
		assert.Equal(t, "error: connect to neo4j at "+strconv.Quote(uri)+": the URI's port is 0, which names no server\n", r.Stderr)
	}
}

// An "@" marks a user name or password, so the message never quotes the URI. The rows include a password that
// ends the authority early, a URI with no "//" and one that does not parse.
func TestDiff_RefusesAURIWithUserinfo(t *testing.T) {
	t.Parallel()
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
		t.Run(uri, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, "neo4j", "diff", "--uri", uri, missingSchema)
			assert.Equal(t, cli.ExitUsage, r.Code)
			assert.Equal(t, "error: connect to neo4j: the URI holds an \"@\", which marks a user name or password; "+
				"pass them with --username and --password\n", r.Stderr)
			assert.Empty(t, r.Stdout)
		})
	}
}

// An unreachable server fails at once, not after the driver's retry window.
func TestDiff_VerifiesTheServerBeforeItQueries(t *testing.T) {
	t.Parallel()
	for _, uri := range []string{"bolt://" + unreachable, "neo4j://" + unreachable} {
		t.Run(uri, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, "neo4j", "diff", "--uri", uri, validSchema)
			assert.Equal(t, cli.ExitRuntime, r.Code)
			assert.Contains(t, r.Stderr, "error: verify neo4j connectivity at "+strconv.Quote(uri))
			assert.Empty(t, r.Stdout)
		})
	}
}
