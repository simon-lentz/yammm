---
max_turns: 40
timeout_seconds: 600
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit, Bash]
---

Write store.go with this function:

    func store(ctx context.Context, s schema.Schema, snap graph.Snapshot, run runner) error

It prepares a new, empty Neo4j Enterprise database for the schema, writes the snapshot to it with the yammm Go library, and returns an error when a relationship was not written. main.go has the type runner.

No Go toolchain works here, so you cannot build it. The library's source is in vendor/.
