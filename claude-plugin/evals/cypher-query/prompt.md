---
max_turns: 15
timeout_seconds: 600
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit, Bash]
---

I have Person nodes and KNOWS relationships in Neo4j. Write a Cypher query that returns the shortest path between two people by name, with at most 6 hops.
