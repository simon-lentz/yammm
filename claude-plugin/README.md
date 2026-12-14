# yammm Claude Code Plugin

Teaches Claude Code the yammm schema language, its Go library and its CLI, and validates each `.yammm` file that Claude writes.

## Install

In a Claude Code session:

```txt
/plugin marketplace add simon-lentz/yammm
/plugin install yammm@yammm
/yammm:setup
```

`/yammm:setup` gives the install commands for the optional tools: the `yammm` CLI, `yammm-lsp` and `jq`.

- To pin a release, add the marketplace as `simon-lentz/yammm@<tag>`.
- To use a local clone, add `/absolute/path/to/yammm` as the marketplace.
- To update, run `claude plugin marketplace update yammm`, then `claude plugin update yammm@yammm`.

To work on the plugin, load it for one session, and run `/reload-plugins` after an edit:

```bash
claude --plugin-dir /absolute/path/to/yammm/claude-plugin
```

## Skills

| Skill | Use |
| ----- | --- |
| `yammm` | Loads on any yammm question or `.yammm` file. Its `references/` hold the details |
| `/yammm:author-schema [description]` | Writes a schema from requirements |
| `/yammm:review-schema [path]` | Reviews a schema and reports errors, warnings and suggestions |
| `/yammm:setup [tool]` | Gives install commands for missing tools |

## Hooks

| Event | Action |
| ----- | ------ |
| A session starts | Reports missing tools, and tools whose version differs from the plugin's |
| Claude edits a `.yammm` file | Runs `yammm validate` and gives Claude its errors and warnings. Needs `yammm` and `jq` |

Neither hook blocks.

## Troubleshooting

| Problem | Check |
| ------- | ----- |
| A skill does not load | `/plugin` lists `yammm@yammm` as enabled |
| No validation after an edit | `command -v yammm && command -v jq` finds both |
| No editor diagnostics | `command -v yammm-lsp` finds it |
