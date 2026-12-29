---
max_turns: 40
timeout_seconds: 600
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit, Bash]
---

Write a yammm schema in clinic.yammm for a small clinic.

- A patient has a record number like MRN-004211, a name, a birth date, and sometimes a phone number.
- A doctor has a license number, a name and one specialty: cardiology, pediatrics or general.
- An appointment is one patient with one doctor. It has a start, sometimes an end, and a status: booked, done or cancelled. A cancelled appointment must have a reason.
- An appointment can have notes. A note has a number and a text, and means nothing without its appointment.

To show that the last rule on appointments works, write broken.json. It has two appointments without a reason, one booked and one cancelled, and all else in it is right. Check it against the schema with yammm, and save what the command prints in check.txt.
