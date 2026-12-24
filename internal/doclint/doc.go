// Package doclint holds documentation gates of the module. Each gate returns how many items it read, so a
// caller can hold a floor: a walk that reads nothing reports nothing.
//
// # Doc links
//
// [AssertNoDanglingLinks] reports each doc link that names nothing. A link is what go/doc/comment makes one:
// a bracketed name whose final component is a capitalized Go identifier (Name, Type.Method, pkg.Name), or a
// bracketed package. Any other bracketed lowercase name renders as literal text. The gate reports one that
// names an unexported declaration of the module, in a package doc or the doc of an exported declaration, field
// or interface method, and cannot see one that names a deleted symbol.
//
// The resolution unit is the directory, test files included, so a doc comment can anchor a regression test by
// name. Where git can list the tracked files, only those are read. The build context pins GOOS and GOARCH to
// linux/amd64, sets no build tag, and takes cgo, the Go release, GOEXPERIMENT and the architecture feature
// tags from the run. A test file is read under any build constraint, and a non-test file that the context
// excludes is outside the gate. When the context excludes every non-test file of a directory, a link into the
// directory resolves against those files' names, save one whose constraint is the bare "ignore".
//
// A qualified link resolves its package part against the file's own imports, then as the referencing
// package's own name, then as the name of one in-module package alone. A link outside the module is skipped,
// and two paths under the module's own are outside it: a directory that carries its own go.mod, and a first
// element such as v2 that names no directory here. A link under the module's path that no package holds
// dangles.
//
// A directory named testdata or node_modules, one whose name begins with "." or "_", and each directory below
// one named vendor hold no package. A directory named vendor that holds code is a package. go.mod's ignore
// directive is not read.
//
// # Doc comments
//
// [AssertDocCommentsRender] reports each doc comment that go doc does not show as written:
//
//   - a comment that a blank line detaches from the exported declaration, spec or struct field it opens by
//     naming
//   - a doc comment that opens by naming another declaration of its file
//   - asterisk or underscore emphasis, or a code fence, outside a code block
//
// It does not read test files, which go doc does not render. A detached comment that opens with any other
// word reads as a note.
//
// # Comment lengths
//
// [AssertCommentLengths] reports each comment that is over its limit:
//
//   - the doc comment of an exported name: 4 sentences and 100 words
//   - the doc comment of an unexported name, and every doc comment in a test file: 2 sentences and 50 words
//   - any other comment: 2 lines and 50 words
//
// A doc comment is one attached to a declaration, a field or an interface method outside a function body. A
// full stop, a question mark or an exclamation mark ends a sentence where white space follows it, so an
// abbreviation ends one too. Each paragraph, heading and list item also ends one.
//
// It does not read package docs, the code blocks of a doc comment, directives, an Example function's output,
// generated files, or a directory the doc link gate skips by its name, such as testdata.
//
// # Code names
//
// [AssertCitedCodesExist] reads the diagnostic code names in tracked Go comments, in Markdown files, and in
// the lines of a shell script that open on "#", outside testdata and the caller's exclusions. A code name is
// an E_ or W_ word in capitals, or the capitals that open a longer word, as in E_TYPE_MISMATCHes. A name that
// ends in an underscore and is followed by an asterisk, as in E_SNAPSHOT_*, cites a family and must be the
// prefix of a code. It does not read a Go string literal, nor a shell comment that follows a command on its
// line.
//
// # Invocations
//
// [AssertInvocationsExist] reads each invocation of a program in a Markdown file, testdata included, against
// the commands and flags its caller passes. Outside a git work tree it reads every Markdown file on disk
// under the root. It cannot see a false claim about what a command does.
//
// The Markdown is read as GitHub reads it. An invocation is a line of a fenced code block that opens with the
// program's name, or a code span that starts with the name and white space. A fenced command's first line may
// open with a "$" prompt, and a line that ends in a backslash continues onto the next. An indented code
// block, an HTML block and a fence's info string hold no invocation.
//
// The invocation ends at shell text: a comment, a pipe, a list operator, a redirection, or a word that ends
// in ";". The words after the program name the command, looked up as cobra's Find looks one up: a level at a
// time, every word left read with that level's flags by the rule of cobra's stripFlags. The first word that
// names no subcommand ends the lookup. When the command reached has subcommands, that word is reported unless
// it is a placeholder or a path: a word holding "<", "[", "." or "/".
//
// Every flag is judged against the command the lookup reached, the flags it inherits included, and is read as
// pflag parses it. Brackets and alternatives are read, so [--output <path>] names --output and [-w|--check]
// names both flags. After "--" no word is read.
//
// # Go snippets
//
// [AssertSnippetsCompile] type-checks each Go snippet: a fence marked go in a Markdown file outside testdata,
// and a code block that go doc shows for a package outside internal. A snippet is a file, a list of
// declarations, or the body of a function that returns an error. A fence that is none of these is reported. A
// code block that is none is not read, since nothing marks a block as Go, so the caller's floor is what sees
// one that stops parsing.
//
// A name that the snippet neither declares nor imports is looked up in the caller's [SnippetRules], then as a
// public package of the module. An unused variable is no fault, since a snippet can stop before it uses what it
// makes. Nothing runs, so the gate cannot see a false claim about what a call returns.
//
// # Examples
//
// [ReadExamples] reads the fenced yammm blocks of Markdown files. The fence tag declares a block's genre, and
// the genre decides which gate judges it:
//
//   - [TagYammm] and [TagSnippet] mark illustrative but real code, most of it fragments. [AssertExamplesParse]
//     holds it to the parser.
//   - [TagSchema] marks a complete model. [AssertExamplesLoad] also requires that it loads without an issue at
//     any severity.
//   - [TagInvalid] marks a deliberately wrong example. [AssertInvalidExamplesFail] requires that it names in its
//     own comment the code that refuses it, and fails to load with that code and no other error. A block names a
//     code and not a cause, so one that names E_SYNTAX cannot say which syntax error it teaches.
//   - Any other tag, such as text, go or bash, is not read. Grammar metasyntax belongs under text.
//
// [AssertExamplesDrawTheirCodes] requires that the loader reports the diagnostic code that a comment names in a
// [TagYammm], [TagSnippet] or [TagSchema] block. A code that only instance validation reports, such as
// E_INVARIANT_FAIL, belongs in the prose around the block.
//
// A fragment is not a schema, so [Example.WrapForParsing] and [Example.WrapForLoading] supply the context it
// leaves implicit: a schema declaration, a type shell, a primary key. Leading import declarations are hoisted
// to schema level.
//
// A block loads as the entry of an in-memory module under a synthetic root. A file the block imports is given
// as an empty schema, so the block draws the errors of its own lines alone, and a reference through the
// import's alias is E_UNKNOWN_TYPE. An import whose path the loader refuses gets no stand-in and draws the
// loader's refusal.
//
// # Qualified names
//
// [AssertQualifiedNamesExist] reads pkg.Name and pkg.Type.Member in each code span of a Markdown file outside
// testdata and in each Go comment, and Type.Member in a code span alone. Type is an exported name that a public
// package declares. A package part is resolved in a comment against the file's own imports first, then as the
// name of any package of the module. A name whose first part is no package or type of the module is not read,
// nor is a name alone.
//
// # Markdown links
//
// [AssertMarkdownLinksResolve] reads each link and image of a Markdown file outside testdata, save one with a
// scheme or a host. A path is resolved from the file's directory, or from the root when it opens with "/", and
// must be tracked. A fragment into a Markdown file must be the anchor GitHub gives one of its headings.
//
// # Names
//
// [AssertProcessFreeNames] refuses a process reference in a tracked path's file or directory name, testdata
// included, or in the name of a Test, Fuzz, Benchmark or Example function. A name is split into lowercase
// words at every non-alphanumeric rune and at camel-case boundaries, and a digit run stays on the word before
// it. A process reference is:
//
//   - a listed word such as residue or fixpass, alone or with a plural ending
//   - a stage word such as group or step that carries a number, as in group3 or group_3a
//   - gate followed by fix, or fix followed by pass or diff
//   - a letter and a number, as in g11, p2 or a_323
//
// A version such as v2, o1 for constant time and a listed standard term such as k8s or x509 pass. No shape
// tells such a term from a row identifier, so a term off the list is reported.
package doclint
