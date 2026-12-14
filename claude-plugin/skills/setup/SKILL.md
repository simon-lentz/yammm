---
name: setup
description: >-
  Install and configure yammm toolchain (CLI, LSP, jq).
  Use when setting up yammm for the first time or when
  a session warning reports missing tools.
disable-model-invocation: true
user-invocable: true
allowed-tools: Bash
argument-hint: "[tool-name]"
---

# yammm Toolchain Setup

## Current Environment

```!
uname -s
uname -m
command -v yammm && yammm --version 2>&1 || echo "yammm: not installed"
command -v yammm-lsp && yammm-lsp --version 2>&1 || echo "yammm-lsp: not installed"
command -v jq && jq --version 2>&1 || echo "jq: not installed"
```

Give the install commands for each missing tool, or for the tool in `$ARGUMENTS` alone. Print them for the user to run. Do not run `sudo`, move files to a system directory or change PATH without the user's consent.

## yammm and yammm-lsp

`yammm` is the CLI, and the plugin's validation hook runs it. `yammm-lsp` gives diagnostics, completion, hover and go-to-definition.

With Go installed:

```bash
go install github.com/simon-lentz/yammm/cmd/yammm@latest
go install github.com/simon-lentz/yammm/cmd/yammm-lsp@latest
```

Without Go, download the archive for the platform from `https://github.com/simon-lentz/yammm/releases/latest`. The names are `yammm-<version>-<platform>` and `yammm-lsp-<version>-<platform>`, where the version is a tag such as `v0.21.1`:

- `.tar.gz` for `darwin-arm64`, `darwin-amd64`, `linux-arm64` and `linux-amd64`
- `.zip` for `windows-amd64` and `windows-arm64`

```bash
tar xzf yammm-<version>-darwin-arm64.tar.gz
sudo mv yammm /usr/local/bin/
```

Check the result with `yammm --version` and `yammm-lsp --version`.

## jq

The validation hook needs it, and skips silently without it.

| Platform | Command |
| -------- | ------- |
| macOS | `brew install jq` |
| Debian/Ubuntu | `sudo apt-get install jq` |
| Windows | `winget install jqlang.jq` |
