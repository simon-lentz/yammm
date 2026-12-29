---
type: regex
target: { source: file, path: check.txt }
pattern: '^(?![\s\S]*(Order\[[01]\]|Customer\[))[\s\S]*Order\['
---
