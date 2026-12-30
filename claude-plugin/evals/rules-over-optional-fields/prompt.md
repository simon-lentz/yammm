---
max_turns: 40
timeout_seconds: 600
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit, Bash]
---

Add two rules to shop.yammm: an order never ships before it is placed, and a reference always starts with REF-. Then check orders.json against it with yammm, and save what the command prints in check.txt. Do not change orders.json.
