//go:build neo4j_integration

package integration

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/testcontainers/testcontainers-go"
	tcneo4j "github.com/testcontainers/testcontainers-go/modules/neo4j"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// defaultImage is pinned, so a suite failure follows a code change and not a registry's. It is Enterprise,
// since NOT NULL, TYPE and NODE KEY constraints are Enterprise-only.
const defaultImage = "neo4j:2026.10.2-enterprise"

const adminPassword = "yammm-integration"

// shared is the one container every test in this package uses, since starting Neo4j costs tens of seconds.
var shared struct {
	driver  neo4jdriver.Driver
	uri     string // the container's Bolt URL
	cleanup func()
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

	shared.driver = driver
	shared.uri = uri
	return nil
}

// readyTimeout bounds the wait between an open Bolt port and a database that can answer.
const readyTimeout = 2 * time.Minute

// awaitReachable retries VerifyConnectivity until the driver answers or readyTimeout passes, and reports the
// last error. The Bolt port opens before the database answers, and the driver returns DatabaseUnavailable in
// between.
func awaitReachable(ctx context.Context, driver neo4jdriver.Driver) error {
	deadline := time.Now().Add(readyTimeout)
	for attempt := 1; ; attempt++ {
		err := driver.VerifyConnectivity(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return fmt.Errorf("after %d attempts over %s: %w", attempt, readyTimeout, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("after %d attempts: %w", attempt, ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

// isolatedDriver returns a driver with its own connection pool, closed when the test ends. A test that
// provokes a server error takes one; the package doc says why.
func isolatedDriver(t *testing.T) neo4jdriver.Driver {
	t.Helper()
	d, err := neo4jdriver.NewDriver(shared.uri, neo4jdriver.BasicAuth("neo4j", adminPassword, ""))
	if err != nil {
		t.Fatalf("opening an isolated driver against %s: %v", shared.uri, err)
	}
	t.Cleanup(func() { _ = d.Close(context.Background()) })
	return d
}

func driver(t *testing.T) neo4jdriver.Driver {
	t.Helper()
	return shared.driver
}

func run(t *testing.T, ctx context.Context, stmt string) {
	t.Helper()
	if _, err := neo4jdriver.ExecuteQuery(ctx, driver(t), stmt, nil,
		neo4jdriver.EagerResultTransformer); err != nil {
		t.Fatalf("executing %q: %v", stmt, err)
	}
}

// query executes one statement and returns its records as the maps the driver produces, which
// [github.com/simon-lentz/yammm/neo4j.ParseIndexes] and its siblings read.
func query(t *testing.T, ctx context.Context, stmt string) []map[string]any {
	t.Helper()
	result, err := neo4jdriver.ExecuteQuery(ctx, driver(t), stmt, nil,
		neo4jdriver.EagerResultTransformer)
	if err != nil {
		t.Fatalf("executing %q: %v", stmt, err)
	}
	records := make([]map[string]any, 0, len(result.Records))
	for _, rec := range result.Records {
		records = append(records, rec.AsMap())
	}
	return records
}

// dropAll removes every constraint and index in the database, LOOKUP indexes excepted.
func dropAll(t *testing.T, ctx context.Context) {
	t.Helper()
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
			if _, err := neo4jdriver.ExecuteQuery(ctx, driver(t), drop, nil,
				neo4jdriver.EagerResultTransformer); err != nil {
				t.Fatalf("executing %q: %v", drop, err)
			}
		}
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
		if time.Now().After(deadline) {
			t.Fatalf("%d index(es) still POPULATING after 2m", populating)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func single(t *testing.T, ctx context.Context, stmt string) map[string]any {
	t.Helper()
	records := query(t, ctx, stmt)
	if len(records) != 1 {
		t.Fatalf("%q returned %d records, want exactly 1", stmt, len(records))
	}
	return records[0]
}
