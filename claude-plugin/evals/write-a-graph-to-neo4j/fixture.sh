#!/usr/bin/env bash
set -euo pipefail

cat >main.go <<'EOF'
package main

// runner executes one statement through the Neo4j driver, and returns the Record.AsMap() of each record.
type runner func(statement string, params map[string]any) ([]map[string]any, error)

func main() {}
EOF

# A run cannot build Go. It can read yammm's source here, as a project that uses the library can.
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
mkdir -p vendor/github.com/simon-lentz/yammm
(cd "$root" && git ls-files '*.go' ':!:*_test.go' ':!:*testdata/*' | tar cf - -T -) | tar xf - -C vendor/github.com/simon-lentz/yammm
cat >go.mod <<'EOF'
module example.com/shop

go 1.27.5

require github.com/simon-lentz/yammm v0.23.0
EOF
