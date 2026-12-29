---
type: regex
target: { source: file, path: check.txt }
pattern: '^(?![\s\S]*\bE_[A-Z_]+[\s\S]*\bE_[A-Z_]+)[\s\S]*\bE_INVARIANT_FAIL\b'
---
