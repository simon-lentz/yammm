---
max_turns: 40
timeout_seconds: 600
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit, Bash]
---

Write main.go. It takes the path of a JSON file, loads shop.yammm, and validates the file against it with the yammm Go library. orders.json shows the file's shape.

It prints the code, the path and the message of each problem and exits 1. Without a problem, it exits 0. An order whose customer is not in the file is a problem too. Print the schema's warnings, but do not fail for them.

No Go toolchain works here, so you cannot build it. The library's source is in vendor/.
