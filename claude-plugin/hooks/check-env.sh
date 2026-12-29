#!/usr/bin/env bash
# check-env.sh — SessionStart hook: report a missing tool, or a yammm whose version is not the plugin's.
#
# Plain stdout reaches Claude alone, and only the user can run /yammm:setup. So the report goes out as JSON, with
# systemMessage for the user and additionalContext for Claude (code.claude.com/docs/en/hooks). It blocks nothing.
set -euo pipefail

message=""

# add appends one line to the message. printf writes the JSON, because jq can be the missing tool, so a line holds
# no quote and no backslash.
add() { message="${message:+$message\\n}$1"; }

have_yammm=1
command -v yammm >/dev/null 2>&1 || have_yammm=""
have_jq=1
command -v jq >/dev/null 2>&1 || have_jq=""

if [ -z "$have_yammm" ]; then
  add "yammm plugin: the yammm command is not installed, so no schema or data file is checked. Run /yammm:setup."
fi
if [ -z "$have_jq" ]; then
  add "yammm plugin: jq is not installed, so a schema is not validated after an edit. Run /yammm:setup."
fi

# --- Version staleness ---
# The plugin's version and the library's move together. A `go install` build reports its tag. A build from a
# checkout reports a pseudo-version, with a commit's time and hash, or "dev" without VCS data.

# version_lt compares release triples; the caller strips the suffixes.
version_lt() {
  awk -v a="$1" -v b="$2" 'BEGIN {
    split(a, x, "."); split(b, y, ".")
    for (i = 1; i <= 3; i++) {
      if (x[i]+0 < y[i]+0) exit 0
      if (x[i]+0 > y[i]+0) exit 1
    }
    exit 1
  }'
}

# CDPATH= keeps cd from printing the directory it chose.
plugin_root="${CLAUDE_PLUGIN_ROOT:-$(CDPATH='' cd "$(dirname "$0")/.." && pwd)}"
manifest="$plugin_root/.claude-plugin/plugin.json"

if [ -n "$have_yammm" ] && [ -n "$have_jq" ] && [ -f "$manifest" ]; then
  plugin_version="$(jq -r '.version // empty' "$manifest" 2>/dev/null)" || plugin_version=""
  reported="$(yammm --version 2>/dev/null | head -1 | awk '{print $NF}' | tr -cd '0-9A-Za-z.+-')" || reported=""
  reported="${reported#v}"
  plug_cmp="${plugin_version%%[-+]*}"
  rep_cmp="${reported%%[-+]*}"
  if [ -z "$plugin_version" ] || [ -z "$reported" ] || [ "$rep_cmp" = "$plug_cmp" ]; then
    :
  elif [ "$reported" = "dev" ] || [[ "$reported" =~ [0-9]{14}-[0-9a-f]{12} ]]; then
    add "yammm plugin v$plugin_version: yammm reports the version $reported, so it cannot be compared with the plugin."
  elif version_lt "$rep_cmp" "$plug_cmp"; then
    add "yammm plugin v$plugin_version: yammm v$reported is older and can reject newer syntax. Run: go install github.com/simon-lentz/yammm/cmd/yammm@v$plugin_version"
  else
    add "yammm plugin v$plugin_version: yammm v$reported is newer. Run: claude plugin marketplace update yammm, then claude plugin update yammm@yammm"
  fi
fi

if [ -n "$message" ]; then
  printf '{"systemMessage":"%s","hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"%s"}}\n' "$message" "$message"
fi
