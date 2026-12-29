#!/usr/bin/env bash
set -euo pipefail

cat >shop.yammm <<'EOF'
schema "shop"

type Customer {
    id String[1, 20] primary
    email String[3, 200] required
}

type Product {
    sku String[1, 20] primary
    name String[1, 200] required
}

part type Line {
    number String[1, 4] primary
    sku String[1, 20] required
    quantity Integer[1, _] required
}

type Order {
    id String[1, 20] primary
    placed_on Date required
    shipped_on Date
    reference String[1, 40]
    status Enum["open", "shipped", "returned"] required

    --> PLACED_BY (one) Customer
    *-> LINES (one:many) Line
}
EOF

cat >orders.json <<'EOF'
{
  "Customer": [
    {"id": "c1", "email": "ada@example.com"},
    {"id": "c2", "email": "lin@example.com"}
  ],
  "Order": [
    {
      "id": "o1", "placed_on": "2026-11-02", "status": "open",
      "placed_by": {"_target_id": "c1"},
      "lines": [{"number": "1", "sku": "A-1", "quantity": 2}]
    },
    {
      "id": "o2", "placed_on": "2026-11-03", "shipped_on": "2026-11-05", "status": "shipped",
      "placed_by": {"_target_id": "c2"},
      "lines": [{"number": "1", "sku": "B-7", "quantity": 1}, {"number": "2", "sku": "A-1", "quantity": 4}]
    }
  ]
}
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
