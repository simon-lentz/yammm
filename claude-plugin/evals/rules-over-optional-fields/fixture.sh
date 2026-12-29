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
  "Customer": [{"id": "c1", "email": "ada@example.com"}],
  "Order": [
    {
      "id": "o1", "placed_on": "2026-11-02", "status": "open",
      "placed_by": {"_target_id": "c1"}, "lines": [{"number": "1", "sku": "A-1", "quantity": 2}]
    },
    {
      "id": "o2", "placed_on": "2026-11-03", "shipped_on": "2026-11-03", "reference": "REF-1001", "status": "shipped",
      "placed_by": {"_target_id": "c1"}, "lines": [{"number": "1", "sku": "B-7", "quantity": 1}]
    },
    {
      "id": "o3", "placed_on": "2026-11-05", "shipped_on": "2026-11-04", "reference": "REF-1002", "status": "shipped",
      "placed_by": {"_target_id": "c1"}, "lines": [{"number": "1", "sku": "A-1", "quantity": 1}]
    },
    {
      "id": "o4", "placed_on": "2026-11-06", "reference": "PO-REF-1003", "status": "open",
      "placed_by": {"_target_id": "c1"}, "lines": [{"number": "1", "sku": "A-1", "quantity": 1}]
    },
    {
      "id": "o5", "placed_on": "2026-11-07", "reference": "REF-1004-1005-1006-1007-1008-1009-1010-1011", "status": "open",
      "placed_by": {"_target_id": "c1"}, "lines": [{"number": "1", "sku": "A-1", "quantity": 1}]
    }
  ]
}
EOF
