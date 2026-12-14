#!/usr/bin/env bash
# validate-yammm.sh — PostToolUse hook: run `yammm validate` on an edited .yammm file and give Claude what it
# prints.
#
# It reads the tool call as JSON on stdin and exits 0 on every path, so it never blocks the call. Plain stdout
# from a PostToolUse hook reaches only the debug log, so the diagnostics go out as
# hookSpecificOutput.additionalContext (code.claude.com/docs/en/hooks).
#
# Output decides, not exit status: a schema with warnings alone exits 0, and W_ANNOTATION_SHADOWED is the only
# sign that a re-declaration dropped an annotation.
#
# Try it without the plugin:
#     echo '{"tool_input":{"file_path":"/tmp/broken.yammm"}}' | ./validate-yammm.sh | jq .

set -euo pipefail

# check-env.sh warns about a missing jq or yammm.
if ! command -v jq >/dev/null 2>&1; then
  exit 0
fi

tool_input=$(cat)
file_path=$(printf '%s' "$tool_input" | jq -r '.tool_input.file_path // empty')

# The matcher in hooks.json reads tool names, not file names.
case "$file_path" in
  *.yammm) ;;
  *)       exit 0 ;;
esac

if ! command -v yammm >/dev/null 2>&1; then
  exit 0
fi

# Diagnostics go to stderr, and the exit status decides nothing.
validate_output=$(yammm validate "$file_path" 2>&1) || true

if [ -z "$validate_output" ]; then
  exit 0
fi

jq -cn --arg ctx "$validate_output" '{
  hookSpecificOutput: {
    hookEventName: "PostToolUse",
    additionalContext: $ctx
  }
}'
