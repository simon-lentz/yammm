//go:build ignore

// Package main is a generator no host builds into the package; its import is
// not the package's, and its row is not read.
//
// # Dependencies
//
//	constrained  ──imports──▶  absent, extra
package main

import _ "depfixture/absent"

func main() {}
