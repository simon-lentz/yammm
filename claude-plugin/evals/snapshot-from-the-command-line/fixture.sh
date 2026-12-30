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
      "PLACED_BY": "c1",
      "LINES": [{"number": "1", "sku": "A-1", "quantity": 2}]
    },
    {
      "id": "o2", "placed_on": "2026-11-03", "shipped_on": "2026-11-05", "status": "shipped",
      "PLACED_BY": "c2",
      "LINES": [{"number": "1", "sku": "B-7", "quantity": 1}, {"number": "2", "sku": "A-1", "quantity": 4}]
    }
  ]
}
EOF
