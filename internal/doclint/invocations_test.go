package doclint_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func invocationRules() doclint.CommandRules {
	help := doclint.Flag{Name: "help", Shorthand: "h", NoValue: true}
	inherited := []doclint.Flag{{Name: "format"}, {Name: "no-color", NoValue: true}, help}
	with := func(own ...doclint.Flag) []doclint.Flag { return append(own, inherited...) }
	return doclint.CommandRules{
		Program: "yammm",
		Commands: []doclint.Command{
			{Path: "", Flags: with(doclint.Flag{Name: "version", Shorthand: "v", NoValue: true})},
			{Path: "check", Flags: with(doclint.Flag{Name: "type"}, doclint.Flag{Name: "from"})},
			{Path: "fmt", Flags: with(doclint.Flag{Name: "write", Shorthand: "w", NoValue: true}, doclint.Flag{Name: "check", NoValue: true})},
			{Path: "gen", Flags: with(doclint.Flag{Name: "to"}, doclint.Flag{Name: "output"})},
			{Path: "snapshot", Flags: with()},
			{Path: "snapshot save", Flags: with(doclint.Flag{Name: "output", Shorthand: "o"}, doclint.Flag{Name: "into"})},
		},
	}
}

// invocationDoc holds one case a line. A trailing comment states the line's number, and its case where the
// text does not.
const invocationDoc = "# Fixture\n" +
	"\n" +
	"Run `yammm check schema.yammm data.json --type User` to validate.\n" + // 3: clean
	"Run `yammm check --bogus x` here.\n" + // 4: an unknown flag
	"Run `yammm fmt --to md x.yammm`.\n" + // 5: a flag of another command
	"Run `yammm verify x.yammm`.\n" + // 6: an unknown command
	"Run `yammm snapshot bogus x.ys`.\n" + // 7: an unknown subcommand
	"Run `yammm snapshot <subcommand>` or `yammm [command]` or `yammm schema.yammm`.\n" + // 8: placeholders and a path
	"Name `yammm` alone; ``yammm check --twice`` is a double-backtick span.\n" + // 9: the name alone is not read
	"The unclosed and escaped spans are edgeDoc's, each a paragraph of its own:\n" +
	"in one paragraph a span may cross a line.\n" +
	"Padded ` yammm check --type T ` reads without its spaces.\n" + // 12: clean
	"\n" +
	"```sh\n" +
	"$ yammm --format json check x.yammm\n" + // 15: a persistent flag before the command
	"yammm check x.yammm | grep --after-pipe\n" +
	"yammm check x.yammm > out --after-redirect\n" +
	"yammm check x.yammm # --in-comment\n" +
	"yammm check x.yammm 2>&1 --after-dup\n" +
	"yammm check x.yammm && yammm --after-and\n" +
	"yammm snapshot save \\\n" + // 21: continued onto 22
	"  -o out.ys --nope x.yammm\n" +
	"yammm fmt -wv x.yammm\n" + // 23: -w takes no value, so v is a shorthand
	"yammm snapshot save -ofile.ys x.yammm\n" + // 24: an attached value
	"yammm snapshot save -o=file.ys x.yammm\n" +
	"yammm fmt [-w|--check|--synopsis-alt] x.yammm\n" + // 26: a synopsis's alternatives
	"yammm gen --to md [--output <path>] [--synopsis-opt]\n" + // 27: a synopsis's options
	"yammm check -- --after-dashes\n" +
	"yammm snapshot -o out.ys save x.yammm\n" + // 29: cobra's lookup takes out.ys as -o's value
	"yammm check --no-color=true x.yammm\n" +
	"yammm check x.yammm; yammm --after-semicolon\n" +
	"```\n" +
	"~~~\n" +
	"yammm tilde --in-tilde\n" + // 34: an unknown command, and a flag the program lacks
	"```\n" +
	"yammm check --backticks-in-tilde\n" + // 36: ``` does not close ~~~
	"```\n" +
	"~~~\n" +
	"````md\n" +
	"```\n" +
	"yammm check --inner-fence\n" + // 41: ``` does not close ````
	"```\n" +
	"````\n" +
	"After the fences `yammm check --after-fences`.\n"

// invocationFiles holds the documents of [invocationRules], and a file the gate does not read.
var invocationFiles = map[string]string{
	"README.md":    invocationDoc,
	"docs/crlf.md": "```\r\nyammm check --crlf x.yammm\r\n```\r\n",
	"notes.txt":    "`yammm check --not-markdown`\n",
}

// edgeDoc holds the fence and span shapes a reading can get wrong. Each line the gate must report carries a
// flag that names its case, and a line it must not read would be reported if it were.
const edgeDoc = "```\n" +
	"yammm check x.yammm\n" +
	"```   \n" + // 3: a closing run followed by spaces closes
	"After it `yammm check --after-spaced-close`.\n" +
	"\n" +
	"  - item:\n" +
	"    ```sh\n" + // 7: a fence inside a list item
	"    yammm check --indented-fence\n" +
	"    ```\n" +
	"\n" +
	"```sh\n" +
	"echo `yammm check --span-in-fence`\n" + // 12: a span inside a fence is not read
	"yammm check --continued-at-close \\\n" + // 13: a continued last line is read at the close
	"```\n" +
	"```\n" +
	"yammm check --next-block\n" + // 16: nothing carries over from the block before
	"yammm\n" + // 17: the program alone
	"$  yammm check --two-space-prompt\n" +
	"```\n" +
	"``\n" + // 20: two backticks open no fence
	"\n" +
	"`yammm check --after-two-backticks`\n" +
	"\n" +
	"```yammm check --info-backtick``` is a span, not a fence\n" +
	"\n" +
	"~~~ `x`\n" + // 26: a tilde fence's info string may hold a backtick
	"yammm check --in-tilde-with-backtick-info\n" +
	"~~~\n" +
	"```\n" +
	"```sh\n" + // 30: a run with an info string does not close
	"yammm check --after-info-line\n" +
	"`````\n" + // 32: a longer run closes
	"After `yammm check --after-long-close`.\n" +
	"\n" +
	"`yammm check ``x --mixed-runs`\n" + // 35: a run of another length does not close
	"\n" +
	"``yammm check --unclosed-run`\n" + // 37: an unclosed run is literal
	"\n" +
	"` yammm check --leading-space-only`\n" + // 39: one space is stripped only from both ends
	"\n" +
	"`a` yammm check --between-spans `b`\n" + // 41: a closing run opens nothing
	"\n" +
	"`yammm\tcheck --after-tab`\n" +
	"\n" +
	"An unclosed `yammm check --unclosed span.\n" +
	"\n" +
	"Escaped \\`yammm check --escaped\\` is literal.\n" +
	"\n" +
	"<a title=\"`\"> text `yammm check --after-html` end\n" + // 49: an HTML tag takes its backtick first
	"\n" +
	"~~~ `yammm check --in-info-string`\n" + // 51: the opening line is not read
	"~~~\n" +
	"`yammm check\n" + // 53: a span crosses its paragraph's lines
	"--crossing-span`\n" +
	"\n" +
	"```\n" +
	"\\\n" + // 57: a backslash alone continues onto the text
	"yammm check --after-lone-backslash\n" +
	"```\n" +
	"| run |\n" + // 60: GitHub's table unescapes a pipe inside a span
	"| --- |\n" +
	"| `yammm check --in-table \\| cat` |\n" +
	"\n" +
	"`yammm check\r\n" + // 64: a CRLF ending in a span reads as one space
	"--crlf-span`\n" +
	"\n" +
	"```\n" +
	"$ \\\n" + // 68: a prompt alone on a continued line
	"yammm check --after-lone-prompt\n" +
	"```\n" +
	"```\n" +
	"yammm check --at-the-end \\\n" // 72: an unclosed fence runs to the end, and its continued line is read

// containerDoc holds fences inside a blockquote and a list item. Each line the gate must read carries a flag
// that names its case.
const containerDoc = "> ```sh\n" +
	"> yammm check --in-quote\n" +
	"> ```\n" +
	"> ```\n" +
	"> yammm check --quote-open\n" +
	"After the quote `yammm check --after-quote`.\n" + // 6: a line outside the quote ends its fence
	"- ```sh\n" +
	"  yammm check --in-list-fence\n" +
	"  ```\n" +
	"`yammm check --after-list-fence`\n" +
	"1. ```sh\n" +
	"   yammm check --in-ordered-fence\n" +
	"   ```\n" +
	"> - ```sh\n" +
	">   yammm check --in-quoted-list\n" +
	">   ```\n" +
	"`yammm check --after-all`\n" +
	"\n" +
	"- ```sh\n" +
	"  yammm check --in-open-list-fence\n" +
	"\n" +
	"Outside `yammm check --after-list-item`\n" // 22: the list item, and its open fence, end here

// resolveDoc holds the lookups and flag words a reading can get wrong. A line the gate must not report would
// be reported if it were misread.
const resolveDoc = "`yammm --no-color verify`\n" + // 1: a flag taking no value takes no word
	"`yammm snapshot [-o|--into] save`\n" + // 2: a synopsis word with alternatives takes none
	"`yammm snapshot x.ys save -o out.ys`\n" + // 3: an operand ends the lookup
	"`yammm check schema data`\n" + // 4: a command without subcommands takes operands
	"`yammm snapshot dir/x`\n" + // 5: a path is no command word
	"`yammm check; --after-semicolon`\n" +
	"`yammm check x || yammm --after-or`\n" +
	"`yammm check x & --after-amp`\n" +
	"`yammm check < in.json --after-lt`\n" +
	"`yammm check x &>log --after-amp-gt`\n" +
	"`yammm check x 1>out --after-fd`\n" +
	"`yammm fmt (--paren-synopsis)`\n" +
	"`yammm fmt --comma-synopsis, x`\n" +
	"`yammm - check --type T`\n" + // 14: a lone dash is not part of the lookup
	"`yammm snapshot [--]`\n" + // 15: a bracketed "--" is a placeholder, not a flag
	"`yammm fmt -zq x.yammm`\n" + // 16: after an unknown shorthand the rest is its value
	"`yammm --format=json verify`\n" + // 17: a flag with "=" takes no word
	"`yammm -vq verify`\n" + // 18: a single-dash word of three characters takes no word
	"`yammm -é verify`\n" + // 19: a single-dash word of three bytes takes no word
	"`yammm check --output x`\n" +
	"`yammm check -=x y`\n" + // 21: "=" first is a shorthand
	"`yammm --help snapshot save`\n" + // 22: a help flag takes no word
	"`yammm --version check`\n" + // 23: and so does --version, judged on the command it precedes
	"`yammm check -h`\n" + // 24: every command defines the help flag
	"`yammm fmt -w= x`\n" + // 25: "=" with nothing after it is the next shorthand
	"`yammm fmt -w=true x`\n" +
	"`yammm check --type -weird x`\n" + // 27: a flag taking a value takes the next word, dash and all
	"`yammm check ; --after-lone-semicolon`\n" +
	"`yammm check -z --after-unknown-shorthand`\n" // 29: judged, an unknown shorthand ends its word and takes none

func TestAssertInvocationsExist_ReportsEveryNameTheCLILacks(t *testing.T) {
	t.Parallel()
	checkOnly := doclint.CommandRules{Program: "yammm", Commands: []doclint.Command{{Path: ""}, {Path: "check"}}}
	wide := []doclint.Flag{{Name: "wide"}}
	for _, tt := range []struct {
		name  string
		files map[string]string
		rules doclint.CommandRules
		want  []string
		n     int
	}{
		{
			// Ten inline spans on lines 3 to 12, nineteen fenced lines, the span on line 44 and the CRLF file's line.
			name:  "a command, a subcommand and a flag",
			files: invocationFiles,
			rules: invocationRules(),
			want: []string{
				"README.md:4: `yammm check --bogus x` passes --bogus, which \"yammm check\" does not define",
				"README.md:5: `yammm fmt --to md x.yammm` passes --to, which \"yammm fmt\" does not define (defined on yammm gen)",
				"README.md:6: `yammm verify x.yammm` names \"verify\", which is no command of \"yammm\"",
				"README.md:7: `yammm snapshot bogus x.ys` names \"bogus\", which is no command of \"yammm snapshot\"",
				"README.md:9: `yammm check --twice` passes --twice, which \"yammm check\" does not define",
				"README.md:21: `yammm snapshot save -o out.ys --nope x.yammm` passes --nope, which \"yammm snapshot save\" does not define",
				"README.md:23: `yammm fmt -wv x.yammm` passes -v, which \"yammm fmt\" does not define (defined on yammm)",
				"README.md:26: `yammm fmt [-w|--check|--synopsis-alt] x.yammm` passes --synopsis-alt, which \"yammm fmt\" does not define",
				"README.md:27: `yammm gen --to md [--output <path>] [--synopsis-opt]` passes --synopsis-opt, which \"yammm gen\" does not define",
				"README.md:34: `yammm tilde --in-tilde` names \"tilde\", which is no command of \"yammm\"",
				"README.md:34: `yammm tilde --in-tilde` passes --in-tilde, which \"yammm\" does not define",
				"README.md:36: `yammm check --backticks-in-tilde` passes --backticks-in-tilde, which \"yammm check\" does not define",
				"README.md:41: `yammm check --inner-fence` passes --inner-fence, which \"yammm check\" does not define",
				"README.md:44: `yammm check --after-fences` passes --after-fences, which \"yammm check\" does not define",
				"docs/crlf.md:2: `yammm check --crlf x.yammm` passes --crlf, which \"yammm check\" does not define",
			},
			n: 31,
		},
		{
			// Lines 2 and 17 are read and clean.
			name:  "fences and spans as CommonMark reads them",
			files: map[string]string{"edges.md": edgeDoc},
			rules: checkOnly,
			want: []string{
				"edges.md:4: `yammm check --after-spaced-close` passes --after-spaced-close, which \"yammm check\" does not define",
				"edges.md:8: `yammm check --indented-fence` passes --indented-fence, which \"yammm check\" does not define",
				"edges.md:13: `yammm check --continued-at-close` passes --continued-at-close, which \"yammm check\" does not define",
				"edges.md:16: `yammm check --next-block` passes --next-block, which \"yammm check\" does not define",
				"edges.md:18: `yammm check --two-space-prompt` passes --two-space-prompt, which \"yammm check\" does not define",
				"edges.md:22: `yammm check --after-two-backticks` passes --after-two-backticks, which \"yammm check\" does not define",
				"edges.md:24: `yammm check --info-backtick` passes --info-backtick, which \"yammm check\" does not define",
				"edges.md:27: `yammm check --in-tilde-with-backtick-info` passes --in-tilde-with-backtick-info, which \"yammm check\" does not define",
				"edges.md:31: `yammm check --after-info-line` passes --after-info-line, which \"yammm check\" does not define",
				"edges.md:33: `yammm check --after-long-close` passes --after-long-close, which \"yammm check\" does not define",
				"edges.md:35: `yammm check ``x --mixed-runs` passes --mixed-runs, which \"yammm check\" does not define",
				"edges.md:43: `yammm\tcheck --after-tab` passes --after-tab, which \"yammm check\" does not define",
				"edges.md:49: `yammm check --after-html` passes --after-html, which \"yammm check\" does not define",
				"edges.md:53: `yammm check --crossing-span` passes --crossing-span, which \"yammm check\" does not define",
				"edges.md:58: `yammm check --after-lone-backslash` passes --after-lone-backslash, which \"yammm check\" does not define",
				"edges.md:62: `yammm check --in-table | cat` passes --in-table, which \"yammm check\" does not define",
				"edges.md:64: `yammm check --crlf-span` passes --crlf-span, which \"yammm check\" does not define",
				"edges.md:69: `yammm check --after-lone-prompt` passes --after-lone-prompt, which \"yammm check\" does not define",
				"edges.md:72: `yammm check --at-the-end` passes --at-the-end, which \"yammm check\" does not define",
			},
			n: 21,
		},
		{
			name:  "every line ending as CommonMark reads it",
			files: map[string]string{"endings.md": "para\r```\ryammm check --cr-only\r```\r\r\n`\r\nyammm check --crlf-lead `\r\n"},
			rules: checkOnly,
			want: []string{
				"endings.md:3: `yammm check --cr-only` passes --cr-only, which \"yammm check\" does not define",
				"endings.md:7: `yammm check --crlf-lead` passes --crlf-lead, which \"yammm check\" does not define",
			},
			n: 2,
		},
		{
			name:  "a prompt is a dollar sign and white space",
			files: map[string]string{"prompt.md": "```\n$yammm check --not-a-prompt\n$\vyammm check --after-vertical-tab\n```\n"},
			rules: checkOnly,
			want:  []string{"prompt.md:3: `yammm check --after-vertical-tab` passes --after-vertical-tab, which \"yammm check\" does not define"},
			n:     1,
		},
		{
			name:  "fences inside containers",
			files: map[string]string{"containers.md": containerDoc},
			rules: checkOnly,
			want: []string{
				"containers.md:2: `yammm check --in-quote` passes --in-quote, which \"yammm check\" does not define",
				"containers.md:5: `yammm check --quote-open` passes --quote-open, which \"yammm check\" does not define",
				"containers.md:6: `yammm check --after-quote` passes --after-quote, which \"yammm check\" does not define",
				"containers.md:8: `yammm check --in-list-fence` passes --in-list-fence, which \"yammm check\" does not define",
				"containers.md:10: `yammm check --after-list-fence` passes --after-list-fence, which \"yammm check\" does not define",
				"containers.md:12: `yammm check --in-ordered-fence` passes --in-ordered-fence, which \"yammm check\" does not define",
				"containers.md:15: `yammm check --in-quoted-list` passes --in-quoted-list, which \"yammm check\" does not define",
				"containers.md:17: `yammm check --after-all` passes --after-all, which \"yammm check\" does not define",
				"containers.md:20: `yammm check --in-open-list-fence` passes --in-open-list-fence, which \"yammm check\" does not define",
				"containers.md:22: `yammm check --after-list-item` passes --after-list-item, which \"yammm check\" does not define",
			},
			n: 10,
		},
		{
			// cobra reads a flag written before a subcommand again one level down, where it may take a value.
			name:  "a level at a time",
			files: map[string]string{"levels.md": "`p --b a c --x`\n\n`p a c --x`\n"},
			rules: doclint.CommandRules{Program: "p", Commands: []doclint.Command{
				{Path: "", Flags: []doclint.Flag{{Name: "b", NoValue: true}}},
				{Path: "a", Flags: []doclint.Flag{{Name: "b"}}},
				{Path: "a c", Flags: []doclint.Flag{{Name: "x", NoValue: true}}},
			}},
			want: []string{"levels.md:1: `p --b a c --x` passes --x, which \"p a\" does not define (defined on p a c)"},
			n:    2,
		},
		{
			name:  "commands and flag words as cobra reads them",
			files: map[string]string{"resolve.md": resolveDoc},
			rules: invocationRules(),
			want: []string{
				"resolve.md:1: `yammm --no-color verify` names \"verify\", which is no command of \"yammm\"",
				"resolve.md:3: `yammm snapshot x.ys save -o out.ys` passes -o, which \"yammm snapshot\" does not define (defined on yammm snapshot save)",
				"resolve.md:12: `yammm fmt (--paren-synopsis)` passes --paren-synopsis, which \"yammm fmt\" does not define",
				"resolve.md:13: `yammm fmt --comma-synopsis, x` passes --comma-synopsis, which \"yammm fmt\" does not define",
				"resolve.md:16: `yammm fmt -zq x.yammm` passes -z, which \"yammm fmt\" does not define",
				"resolve.md:17: `yammm --format=json verify` names \"verify\", which is no command of \"yammm\"",
				"resolve.md:18: `yammm -vq verify` names \"verify\", which is no command of \"yammm\"",
				"resolve.md:18: `yammm -vq verify` passes -q, which \"yammm\" does not define",
				"resolve.md:19: `yammm -é verify` names \"verify\", which is no command of \"yammm\"",
				"resolve.md:19: `yammm -é verify` passes -é, which \"yammm\" does not define",
				"resolve.md:20: `yammm check --output x` passes --output, which \"yammm check\" does not define (defined on yammm gen, yammm snapshot save)",
				"resolve.md:21: `yammm check -=x y` passes -=, which \"yammm check\" does not define",
				"resolve.md:23: `yammm --version check` passes --version, which \"yammm check\" does not define (defined on yammm)",
				"resolve.md:25: `yammm fmt -w= x` passes -=, which \"yammm fmt\" does not define",
				"resolve.md:29: `yammm check -z --after-unknown-shorthand` passes -z, which \"yammm check\" does not define",
				"resolve.md:29: `yammm check -z --after-unknown-shorthand` passes --after-unknown-shorthand, which \"yammm check\" does not define",
			},
			n: 29,
		},
		{
			name:  "a flag's owners in order",
			files: map[string]string{"wide.md": "`yammm --wide`\n"},
			rules: doclint.CommandRules{Program: "yammm", Commands: []doclint.Command{
				{Path: ""}, {Path: "e", Flags: wide}, {Path: "b", Flags: wide}, {Path: "d", Flags: wide}, {Path: "a", Flags: wide}, {Path: "c", Flags: wide},
			}},
			want: []string{"wide.md:1: `yammm --wide` passes --wide, which \"yammm\" does not define (defined on yammm a, yammm b, yammm c, yammm d, yammm e)"},
			n:    1,
		},
		{
			name: "every Markdown spelling",
			files: map[string]string{
				"a.markdown": "`yammm check --absent`\n", "B.MD": "`yammm check --absent`\n",
				"c.Markdown": "`yammm check --absent`\n", "d.mdx": "`yammm check --absent`\n",
			},
			rules: checkOnly,
			want: []string{
				"B.MD:1: `yammm check --absent` passes --absent, which \"yammm check\" does not define",
				"a.markdown:1: `yammm check --absent` passes --absent, which \"yammm check\" does not define",
				"c.Markdown:1: `yammm check --absent` passes --absent, which \"yammm check\" does not define",
			},
			n: 3,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := writeModule(t, tt.files)
			// Five runs, since a report that followed map order would differ between them.
			for range 5 {
				r := &recorder{}
				n := doclint.AssertInvocationsExist(r, root, tt.rules)
				yammmtest.Diff(t, tt.want, r.msgs)
				assert.Equal(t, tt.n, n)
				if t.Failed() {
					return
				}
			}
		})
	}
}

// A table the gate refuses reads no document, and each problem is reported once, in order.
func TestAssertInvocationsExist_RefusesATableWithAGap(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		change func(*doclint.CommandRules)
		want   []string
	}{
		{"no program", func(r *doclint.CommandRules) { r.Program = "" }, []string{`program "" is not one word`}},
		{"two-word program", func(r *doclint.CommandRules) { r.Program = "go tool" }, []string{`program "go tool" is not one word`}},
		{"no entry for the program", func(r *doclint.CommandRules) { r.Commands = r.Commands[1:] }, []string{`the commands hold no entry for the program itself, the path ""`}},
		{"no parent", func(r *doclint.CommandRules) { r.Commands = append(r.Commands[:4], r.Commands[5:]...) }, []string{`command "snapshot save" has no entry for its parent "snapshot"`}},
		{"listed twice", func(r *doclint.CommandRules) { r.Commands = append(r.Commands, doclint.Command{Path: "check"}) }, []string{`command "check" is listed more than once`}},
		{"listed three times", func(r *doclint.CommandRules) {
			r.Commands = append(r.Commands, doclint.Command{Path: "check"}, doclint.Command{Path: "check"})
		}, []string{`command "check" is listed more than once`}},
		{"spacing", func(r *doclint.CommandRules) {
			r.Commands = append(r.Commands, doclint.Command{Path: "snapshot  info"})
		}, []string{`command path "snapshot  info" is not its words joined by single spaces`}},
		{"dashed name", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "--type"})
		}, []string{`command "check" has a flag named "--type", which an invocation cannot spell`}},
		{"long shorthand", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "tee", Shorthand: "tt"})
		}, []string{`command "check" gives --tee the shorthand "tt", which is not one byte an invocation can spell`}},
		{"a name holding =", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "a=b"})
		}, []string{`command "check" has a flag named "a=b", which an invocation cannot spell`}},
		{"an = shorthand", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "tee", Shorthand: "="})
		}, []string{`command "check" gives --tee the shorthand "=", which is not one byte an invocation can spell`}},
		{"a shorthand given twice", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "tee", Shorthand: "t"}, doclint.Flag{Name: "tally", Shorthand: "t"})
		}, []string{`command "check" defines -t twice`}},
		{"a command word an invocation reads as a flag", func(r *doclint.CommandRules) {
			r.Commands = append(r.Commands, doclint.Command{Path: "-x"})
		}, []string{`command path "-x" holds "-x", which an invocation never reads as a command`}},
		{"a command word that ends a command", func(r *doclint.CommandRules) {
			r.Commands = append(r.Commands, doclint.Command{Path: "snapshot #info"})
		}, []string{`command path "snapshot #info" holds "#info", which an invocation never reads as a command`}},
		{"a name holding an alternative bar", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "a|b"})
		}, []string{`command "check" has a flag named "a|b", which an invocation cannot spell`}},
		{"a name a synopsis trims", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "v."})
		}, []string{`command "check" has a flag named "v.", which an invocation cannot spell`}},
		{"a name holding a vertical tab", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "c\vd"})
		}, []string{`command "check" has a flag named "c\vd", which an invocation cannot spell`}},
		{"a name holding a no-break space", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "c\u00a0d"})
		}, []string{`command "check" has a flag named "c\u00a0d", which an invocation cannot spell`}},
		{"a shorthand of more than one byte", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "accent", Shorthand: "é"})
		}, []string{`command "check" gives --accent the shorthand "é", which is not one byte an invocation can spell`}},
		{"a shorthand a synopsis trims", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "tee", Shorthand: "."})
		}, []string{`command "check" gives --tee the shorthand ".", which is not one byte an invocation can spell`}},
		{"a name given twice", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags, doclint.Flag{Name: "type", NoValue: true})
		}, []string{`command "check" defines --type twice`}},
		{"a grandparent without its parent", func(r *doclint.CommandRules) {
			r.Commands = append(r.Commands, doclint.Command{Path: "gen go extra"})
		}, []string{`command "gen go extra" has no entry for its parent "gen go"`}},
		{"a command word ending in a semicolon", func(r *doclint.CommandRules) {
			r.Commands = append(r.Commands, doclint.Command{Path: "x;"})
		}, []string{`command path "x;" holds "x;", which an invocation never reads as a command`}},
		{"the end-of-options marker as a command", func(r *doclint.CommandRules) {
			r.Commands = append(r.Commands, doclint.Command{Path: "--"})
		}, []string{`command path "--" holds "--", which an invocation never reads as a command`}},
		// No bad shorthand is indexed, so two flags that share one are not also reported as defined twice.
		{"two flags that share a bad shorthand", func(r *doclint.CommandRules) {
			r.Commands[1].Flags = append(r.Commands[1].Flags,
				doclint.Flag{Name: "tee", Shorthand: "tt"}, doclint.Flag{Name: "tally", Shorthand: "tt"})
		}, []string{
			`command "check" gives --tally the shorthand "tt", which is not one byte an invocation can spell`,
			`command "check" gives --tee the shorthand "tt", which is not one byte an invocation can spell`,
		}},
		{"four commands without their parents", func(r *doclint.CommandRules) {
			r.Commands = append(r.Commands,
				doclint.Command{Path: "zeta extra"}, doclint.Command{Path: "alpha extra"},
				doclint.Command{Path: "mid extra"}, doclint.Command{Path: "beta extra"})
		}, []string{
			`command "alpha extra" has no entry for its parent "alpha"`,
			`command "beta extra" has no entry for its parent "beta"`,
			`command "mid extra" has no entry for its parent "mid"`,
			`command "zeta extra" has no entry for its parent "zeta"`,
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			rules := invocationRules()
			c.change(&rules)
			root := writeModule(t, invocationFiles)
			// Five runs, since problems found in map order would differ between them.
			for range 5 {
				r := &recorder{}
				assert.Zero(t, doclint.AssertInvocationsExist(r, root, rules))
				yammmtest.Diff(t, c.want, r.msgs)
				if t.Failed() {
					return
				}
			}
		})
	}
}

func TestAssertInvocationsExist_ReadsTheTrackedMarkdown(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"tracked.md":          "`yammm check --tracked`\n",
		"testdata/fixture.md": "`yammm check --fixture`\n",
		"notes/note.md":       "`yammm check --note`\n",
		"gone.md":             "`yammm check`\n",
		"untracked.md":        "`yammm check --untracked`\n",
	} {
		gittree.WriteFile(t, dir, name, []byte(body))
	}
	gittree.Index(t, dir, "tracked.md", "testdata/fixture.md", "notes/note.md", "gone.md")
	require.NoError(t, os.Remove(filepath.Join(dir, "gone.md")))
	r := &recorder{}
	n := doclint.AssertInvocationsExist(r, dir, invocationRules())
	require.Len(t, r.msgs, 4)
	assert.True(t, strings.HasPrefix(r.msgs[0], "reading gone.md: "), r.msgs[0])
	yammmtest.Diff(t, []string{
		"notes/note.md:1: `yammm check --note` passes --note, which \"yammm check\" does not define",
		"testdata/fixture.md:1: `yammm check --fixture` passes --fixture, which \"yammm check\" does not define",
		"tracked.md:1: `yammm check --tracked` passes --tracked, which \"yammm check\" does not define",
	}, r.msgs[1:])
	assert.Equal(t, 3, n)
}
