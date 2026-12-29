---
max_turns: 40
timeout_seconds: 600
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit, Bash]
---

Check orders.json against shop.yammm with yammm, and correct how the data is written where it is wrong. Then save it as the snapshot orders.ys with the metadata env=staging. End your reply with the number of edges that the snapshot holds, alone on the last line.
