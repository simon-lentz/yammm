#!/usr/bin/env bash
set -euo pipefail

cat >subscriptions.yammm <<'EOF'
schema "subscriptions"

abstract type Audited {
    created_at Timestamp required @writeOnce
}

type Plan {
    code String primary
    name String[1, 100] required
    monthly_price Float required
}

part type Seat {
    email Pattern["[^@]+@[^@]+"] required
    role Enum["owner", "member"] required
}

type Subscription extends Audited {
    id UUID primary
    created_at Timestamp required
    start_date Date required
    end_date Date
    status Enum["trial", "active", "cancelled"] required
    cancelled_on Date

    --> ON_PLAN (one) Plan
    *-> SEATS (one:many) Seat

    ! "ends_after_it_starts" end_date > start_date
}
EOF
