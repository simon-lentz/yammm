//go:build neo4j_integration

package integration

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcneo4j "github.com/testcontainers/testcontainers-go/modules/neo4j"

	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// defaultImage is pinned, so a suite failure follows a code change and not a registry's. It is Enterprise,
// since no other edition has a graph type.
const defaultImage = "neo4j:2026.11.0-enterprise"

const adminPassword = "yammm-integration"

// shared is the one container every test in this package uses, since starting Neo4j costs tens of seconds.
var shared struct {
	container *tcneo4j.Neo4jContainer
	uri       string
	driver    neo4jdriver.Driver
	cleanup   func()
}

func TestMain(m *testing.M) {
	code := func() int {
		defer func() {
			if shared.cleanup != nil {
				shared.cleanup()
			}
		}()
		if err := start(); err != nil {
			fmt.Fprintf(os.Stderr, "neo4j integration harness: %v\n", err)
			return 1
		}
		return m.Run()
	}()
	os.Exit(code)
}

func start() error {
	image := defaultImage
	if custom := os.Getenv("YAMMM_NEO4J_TEST_IMAGE"); custom != "" {
		image = custom
	}

	// Generous: the first run pulls the image.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)

	// The default Enterprise image needs the evaluation licence to start, and a Community image ignores it.
	opts := []testcontainers.ContainerCustomizer{
		tcneo4j.WithAdminPassword(adminPassword),
		tcneo4j.WithAcceptEvaluationLicenseAgreement(),
	}

	container, err := tcneo4j.Run(ctx, image, opts...)
	if err != nil {
		cancel()
		// The build tag asks for these tests, so a harness that cannot start fails: a skipped suite exits 0.
		return fmt.Errorf("cannot start %s (is Docker running?): %w", image, err)
	}

	// Registered the moment the container exists, so every failure below tears it down.
	var closeDriver func(context.Context)
	shared.cleanup = func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Minute)
		defer closeCancel()
		if closeDriver != nil {
			closeDriver(closeCtx)
		}
		_ = testcontainers.TerminateContainer(container, testcontainers.StopContext(closeCtx))
		cancel()
	}

	uri, err := container.BoltUrl(ctx)
	if err != nil {
		return fmt.Errorf("cannot resolve the container's Bolt URL: %w", err)
	}

	driver, err := neo4jdriver.NewDriver(uri, neo4jdriver.BasicAuth("neo4j", adminPassword, ""))
	if err != nil {
		return fmt.Errorf("cannot open a driver against %s: %w", uri, err)
	}
	closeDriver = func(closeCtx context.Context) { _ = driver.Close(closeCtx) }

	if err := awaitReachable(ctx, driver); err != nil {
		return fmt.Errorf("cannot reach %s: %w", uri, err)
	}

	shared.container, shared.uri, shared.driver = container, uri, driver
	return nil
}

// readyTimeout bounds the wait between an open Bolt port and a database that can answer.
const readyTimeout = 2 * time.Minute

// awaitReachable retries VerifyConnectivity until the driver answers, ctx ends or readyTimeout passes, and
// reports the last refusal. The Bolt port opens before the database answers, and the driver returns
// DatabaseUnavailable in between.
func awaitReachable(ctx context.Context, driver neo4jdriver.Driver) error {
	deadline := time.Now().Add(readyTimeout)
	var last error
	for attempt := 1; ; attempt++ {
		err := driver.VerifyConnectivity(ctx)
		if err == nil {
			return nil
		}
		// An attempt the context cut short says nothing of the server.
		if last == nil || ctx.Err() == nil {
			last = err
		}
		if ctx.Err() == nil && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
				continue
			}
		}
		return fmt.Errorf("after %d attempts: %w", attempt, last)
	}
}

func driver(t *testing.T) neo4jdriver.Driver {
	t.Helper()
	return shared.driver
}

func run(t *testing.T, ctx context.Context, stmt string) {
	t.Helper()
	_, err := neo4jdriver.ExecuteQuery(ctx, driver(t), stmt, nil,
		neo4jdriver.EagerResultTransformer)
	require.NoError(t, err, stmt)
}

// query executes one statement and returns its records as the maps the driver produces, which
// [github.com/simon-lentz/yammm/neo4j.ParseIndexes] and its siblings read.
func query(t *testing.T, ctx context.Context, stmt string) []map[string]any {
	t.Helper()
	result, err := neo4jdriver.ExecuteQuery(ctx, driver(t), stmt, nil,
		neo4jdriver.EagerResultTransformer)
	require.NoError(t, err, stmt)
	records := make([]map[string]any, 0, len(result.Records))
	for _, rec := range result.Records {
		records = append(records, rec.AsMap())
	}
	return records
}

// dropAll removes the graph type and every constraint and index in the database, LOOKUP indexes excepted.
func dropAll(t *testing.T, ctx context.Context) {
	t.Helper()
	dropElements(t, ctx)
	for _, show := range []string{"SHOW CONSTRAINTS YIELD name", "SHOW INDEXES YIELD name, type"} {
		for _, rec := range query(t, ctx, show) {
			name, _ := rec["name"].(string)
			if name == "" {
				continue
			}
			// Every database starts with its LOOKUP indexes, so they are kept.
			if typ, _ := rec["type"].(string); typ == "LOOKUP" {
				continue
			}
			drop := cypher.DropIndexStatement(name)
			if strings.HasPrefix(show, "SHOW CONSTRAINTS") {
				drop = cypher.DropConstraintStatement(name)
			}
			_, err := neo4jdriver.ExecuteQuery(ctx, driver(t), drop, nil,
				neo4jdriver.EagerResultTransformer)
			require.NoError(t, err, drop)
		}
	}
}

// dropElements empties the graph type. A node's element goes last, since a relationship's can name it.
func dropElements(t *testing.T, ctx context.Context) {
	t.Helper()
	elements := n4j.RemoteElements(readConstraints(t, ctx))
	slices.Reverse(elements)
	for _, e := range elements {
		run(t, ctx, cypher.DropElementStatement(e.EntityType, e.LabelOrType))
	}
}

// awaitIndexes blocks until no index is left POPULATING.
func awaitIndexes(t *testing.T, ctx context.Context) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		populating := 0
		for _, rec := range query(t, ctx, "SHOW INDEXES YIELD state") {
			if state, _ := rec["state"].(string); strings.EqualFold(state, "POPULATING") {
				populating++
			}
		}
		if populating == 0 {
			return
		}
		require.False(t, time.Now().After(deadline), "%d index(es) still POPULATING after 2m", populating)
		time.Sleep(200 * time.Millisecond)
	}
}

func single(t *testing.T, ctx context.Context, stmt string) map[string]any {
	t.Helper()
	records := query(t, ctx, stmt)
	require.Len(t, records, 1, stmt)
	return records[0]
}
