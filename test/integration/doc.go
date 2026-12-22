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
//	go test -tags neo4j_integration ./test/integration/
//
// One container is started per package run and shared by every test. If it cannot
// be started the suite fails rather than skipping, since a skipped suite exits 0.
// A test of an Enterprise-only capability skips on a Community image.
//
// `make test-integration` runs the server matrix, one image of each edition.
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
