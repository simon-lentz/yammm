#!/usr/bin/env bash
set -euo pipefail

cat >library.yammm <<'EOF'
schema "library"

type Author {
    id UUID
    name String[1, 200] required
    email String
    ! "email_has_at" email -> Contains("@")
}

part type Chapter {
    number Integer[1, _] primary
    title String required
}

type Book {
    isbn String[13, 13] primary
    title String required
    format Enum["print", "ebook"] required
    published Date
    --> WRITTEN_BY (one:many) Author
    --> CHAPTERS (many) Chapter
}
EOF

cat >library.json <<'EOF'
{
  "Author": [
    {"id": "7d3f1c52-0b6e-4a0f-9c1e-2f8a5b6c7d01", "name": "Ada Byron"},
    {"id": "7d3f1c52-0b6e-4a0f-9c1e-2f8a5b6c7d02", "name": "Lin Wei", "email": "lin@example.com"},
    {"id": "7d3f1c52-0b6e-4a0f-9c1e-2f8a5b6c7d03", "name": "Sam Reed", "email": "sam.example.com"}
  ],
  "Book": [
    {
      "isbn": "9780000000017", "title": "Engines", "format": "print", "published": "2024-05-02",
      "written_by": [{"_target_id": "7d3f1c52-0b6e-4a0f-9c1e-2f8a5b6c7d01"}, {"_target_id": "7d3f1c52-0b6e-4a0f-9c1e-2f8a5b6c7d02"}],
      "chapters": [{"number": 1, "title": "Gears"}, {"number": 2, "title": "Cards"}]
    }
  ]
}
EOF
