package neo4j

import (
	"context"
	"net"
	"net/url"
	"strings"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"

	"github.com/simon-lentz/yammm/internal/cli"
)

// newDriver creates a driver with basic authentication and dials nothing; [verifyConnectivity] dials. A URI no
// dial can use is a usage error, and one that holds an "@" is refused before any message quotes it, since it
// can hold a password.
func newDriver(ctx context.Context, uri, username, password string) (neo4j.Driver, error) {
	if carriesUserinfo(uri) {
		return nil, cli.Usagef("connect to neo4j: the URI holds an \"@\", which marks a user name or password; pass them with --username and --password")
	}
	driver, err := neo4j.NewDriver(uri, neo4j.BasicAuth(username, password, ""))
	if err != nil {
		return nil, cli.Usagef("connect to neo4j at %q: %w", uri, err)
	}
	if err := checkAddress(ctx, driver.Target()); err != nil {
		_ = driver.Close(ctx)
		return nil, cli.Usagef("connect to neo4j at %q: %w", uri, err)
	}
	return driver, nil
}

// carriesUserinfo reports whether uri holds an "@" anywhere, since a password that holds a slash, a question
// mark or a "#" ends the authority early and a parse would miss it.
func carriesUserinfo(uri string) bool { return strings.Contains(uri, "@") }

// checkAddress refuses a target the driver accepted and no dial can use. The driver writes its default
// port onto a host that names none, so "bolt://h:" arrives as "h::7687".
func checkAddress(ctx context.Context, target url.URL) error {
	if target.Scheme == "bolt+unix" {
		if target.Path == "" {
			return cli.Usagef("the URI names no socket path")
		}
		return nil
	}
	if target.Host == "" {
		return cli.Usagef("the URI names no host")
	}
	_, port, err := net.SplitHostPort(target.Host)
	if err != nil {
		return cli.Usagef("the URI's address: %w", err)
	}
	n, err := net.DefaultResolver.LookupPort(ctx, "tcp", port)
	if err != nil {
		return cli.Usagef("the URI's port: %w", err)
	}
	// Port 0 asks a listener for any free port, so no server is reached at it.
	if n == 0 {
		return cli.Usagef("the URI's port is 0, which names no server")
	}
	return nil
}

// verifyConnectivity reports a server that cannot be reached at uri as a runtime failure. The driver connects
// lazily, so without it the first query fails.
func verifyConnectivity(ctx context.Context, driver neo4j.Driver, uri string) error {
	if err := driver.VerifyConnectivity(ctx); err != nil {
		return cli.Runtimef("verify neo4j connectivity at %q: %w", uri, err)
	}
	return nil
}

// queryRunner executes one read query and returns its records. Recorded records can stand in for a server;
// [driverQueries] reads one.
type queryRunner func(ctx context.Context, database, query string) ([]map[string]any, error)

// driverQueries returns the [queryRunner] that reads from driver.
func driverQueries(driver neo4j.Driver) queryRunner {
	return func(ctx context.Context, database, query string) ([]map[string]any, error) {
		return runQuery(ctx, driver, database, query)
	}
}

func readSession(database string) neo4j.SessionConfig {
	return neo4j.SessionConfig{DatabaseName: database, AccessMode: neo4j.AccessModeRead}
}

func runQuery(ctx context.Context, driver neo4j.Driver, database, query string) ([]map[string]any, error) {
	session := driver.NewSession(ctx, readSession(database))
	defer session.Close(ctx)

	records, err := neo4j.ExecuteRead(ctx, session, func(tx neo4j.ManagedTransaction) ([]map[string]any, error) {
		result, err := tx.Run(ctx, query, nil)
		if err != nil {
			return nil, cli.Runtimef("execute query: %w", err)
		}

		var rows []map[string]any
		for result.Next(ctx) {
			record := result.Record()
			row := make(map[string]any, len(record.Keys))
			for i, key := range record.Keys {
				row[key] = record.Values[i]
			}
			rows = append(rows, row)
		}

		if err := result.Err(); err != nil {
			return nil, cli.Runtimef("read results: %w", err)
		}

		return rows, nil
	})
	if err != nil {
		return nil, err
	}

	return records, nil
}
