//go:build elsewhere

// Package excludeddoc carries its dependency row in a doc.go no host builds
// under the gate's pinned context.
//
// # Dependencies
//
//	excludeddoc  ──imports──▶  leaf, other
package excludeddoc
