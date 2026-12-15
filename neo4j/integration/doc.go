// Package integration round-trips the library's Neo4j packages, schema/cypher
// and neo4j, against a real Neo4j server started in Docker. Every other test of
// them runs without a server, and can share the code's own wrong assumption
// about one.
//
// # Running
//
// A build tag guards the package, so neither `go test ./...` nor the commit gate
// needs Docker:
//
//	go test -tags neo4j_integration ./neo4j/integration/
//
// One container is started per package run and shared by every test. If it cannot
// be started the suite fails rather than skipping, since a skipped suite exits 0.
// A test of an Enterprise-only capability skips on a Community image.
//
// `make test-integration` runs the whole server matrix, one image after another.
// A single image proves less: the servers differ in more than their constraint
// vocabulary.
//
// # Provoking a server error
//
// A message the server rejects before running it, such as a parameter it cannot
// decode, leaves its connection in the Bolt "failed" state. A test that sends
// one takes its own connection pool, through isolatedDriver rather than driver.
// The next query on that connection recovers on 2026.10.2, and on 5.26 it fails
// with "invalid state 4, expected: [0]", so the failure lands on an innocent
// test and on the oldest image alone.
//
// # Edition
//
// The default image is Enterprise, since NOT NULL, TYPE and NODE KEY constraints
// are Enterprise-only. YAMMM_NEO4J_TEST_IMAGE overrides the image. On a Community
// image the Config under test is built with the matching edition, so it emits
// UNIQUE alone and every statement still executes.
//
// # Module
//
// The package stays in the main module so that the repository's one golangci-lint
// run, whose run.build-tags name this package's tag, type-checks it.
package integration
