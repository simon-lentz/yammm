#!/usr/bin/env bash
set -euo pipefail

# Every check warns and none blocks: the plugin is useful without these tools.

have_yammm=1
command -v yammm >/dev/null 2>&1 || have_yammm=""
have_jq=1
command -v jq >/dev/null 2>&1 || have_jq=""

if [ -z "$have_yammm" ]; then
  echo "yammm CLI not found. Schema compilation, formatting, data checking,"
  echo "generation and editor diagnostics will not work. Knowledge, review, and schema authoring"
  echo "are still available."
fi

if [ -z "$have_jq" ]; then
  echo "Optional tool not found: jq, for automatic schema validation on write"
fi

if [ -z "$have_yammm" ] || [ -z "$have_jq" ]; then
  echo ""
  echo "Run /yammm:setup for installation instructions."
fi

# --- Version staleness ---
# The plugin's version and the library's move together. A `go install` build reports its tag, and a build from
# source without VCS data reports "dev".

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
  reported="$(yammm --version 2>/dev/null | head -1 | awk '{print $NF}')" || reported=""
  reported="${reported#v}"
  rep_cmp="${reported%%[-+]*}"
  plug_cmp="${plugin_version%%[-+]*}"
  if [ -z "$plugin_version" ] || [ -z "$reported" ] || [ "$rep_cmp" = "$plug_cmp" ]; then
    exit 0
  fi
  echo ""
  echo "yammm version check (plugin v$plugin_version):"
  if [ "$reported" = "dev" ]; then
    echo "  yammm reports version 'dev' (non-VCS source build); cannot verify it against the plugin"
  elif version_lt "$rep_cmp" "$plug_cmp"; then
    # An older binary is reinstalled, and an older plugin is updated.
    echo "  yammm v$reported is OLDER than this plugin; newer grammar features may be rejected as syntax errors."
    echo "    Update: go install github.com/simon-lentz/yammm/cmd/yammm@v$plugin_version"
  else
    echo "  yammm v$reported is NEWER than this plugin; update the installed yammm plugin to match."
  fi
fi
