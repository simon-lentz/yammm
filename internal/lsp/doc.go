// Package lsp implements a Language Server Protocol (LSP) server for YAMMM schema files
// and YAMMM code blocks embedded in Markdown documents.
//
// The LSP server provides IDE features including:
//   - Real-time diagnostics
//   - Go-to-definition
//   - Hover information
//   - Completion
//   - Document symbols for outline and breadcrumbs
//   - Formatting by [github.com/simon-lentz/yammm/internal/format.Source]
//
// # Annotation Support
//
// Annotation names and their arguments complete, and an annotation name hovers
// with its description and argument hint. Completion and hover read the built-in
// catalogue, [github.com/simon-lentz/yammm/internal/annotation], whose entries the
// loader's validators match one for one. So the editor offers only a name the
// catalogue holds at that placement, and a similarity keyword only inside
// @vector's parentheses. It judges neither the annotated property nor where the
// annotation stands on its line, so the loader can still refuse an offered name:
// one that begins a line, for example, binds to the property above it. The
// loader's diagnostic reports that, from the parse.
//
// Completion is placement-aware: a @ context offers the property-level names,
// and a @@ context the type-level ones. A name that takes arguments inserts its
// parentheses with the cursor inside, where argument completion takes over.
// Argument completion covers the @vector similarity keywords; @@index property
// references are not completed.
//
// Annotation hover is parse-independent — it scans the line rather than the
// analysis snapshot — so it still answers while the document does not compile,
// which is when a reader is most likely to be asking what an annotation means.
//
// The server communicates via JSON-RPC 2.0 over stdio (using creachadair/jrpc2)
// and implements LSP 3.16. It leverages the schema package's Load functions
// for analysis to ensure consistency between CLI and editor behavior.
//
// # Transport
//
// Each message is a header and a body, as the protocol's base specification
// states. The server reads the header's fields by name in any case and ignores a
// field it does not know; a field name holds no space or tab, and a line that
// begins with one is no field. Content-Length is required, given once, and
// digits alone from 0 to 2147483647. The body's buffer starts at 1 MiB and grows
// as the body arrives, to at most twice what arrived, so a stated length the
// client does not send costs at most 1 MiB. A header line is at most 4096 bytes.
//
// Content-Type is optional and given at most once. A Content-Type with no
// charset, or with the charset utf-8 or utf8 in any case, reads the body as
// UTF-8. Another charset draws an InvalidRequest error for a message with an ID
// and for a batch, drops anything else, and the session goes on. Any other fault
// in a header, or an input that ends inside a message, ends the session:
// [Server.RunStdio] returns the fault, and the yammm-lsp command exits 1. A
// Content-Type given twice, an empty one, and one that is no media type,
// type/subtype (RFC 7231), are such faults.
//
// # Lifecycle
//
// The server judges each message against the session's state when it arrives.
// Before initialize, a request draws the protocol's -32002 (ServerNotInitialized).
// From initialize's arrival until its answer is written the server reads no
// further message, so the next is judged against initialize's outcome, finds
// initialize's ID free, and no other handler runs before initialize succeeds; a
// client cannot cancel a running initialize. An initialize answered with an
// error returns the session to uninitialized, so the client may
// send it again, as the protocol's InitializeError.retry allows. Another
// initialize draws InvalidRequest. After shutdown, every request draws
// InvalidRequest. Before initialize and after shutdown, every notification but
// exit is dropped, and a notification named initialize or shutdown is dropped in
// every state. A message whose ID, as written, is that of a message the server
// has not yet answered, whether the server or jrpc2 refuses that message, draws
// InvalidRequest and moves no state. Once the write of an answer has begun, an
// answer under its ID to a later message is written after it. A request for a
// method the server does not handle, an rpc. name among them, draws
// MethodNotFound (-32601). A
// JSON-RPC batch, a JSON array, draws InvalidRequest, since the protocol sends
// one message a frame.
//
// The server reads each message with jrpc2's own parse, so a message jrpc2
// refuses moves no state, and jrpc2 answers it. A body that is neither a JSON
// object nor null, a jsonrpc or method member that is neither a string nor null,
// and an error member that is neither an error object nor null draw ParseError
// (-32700). Any other refused message draws InvalidRequest (-32600): no
// "jsonrpc": "2.0", an ID that is no string, number or null, no method,
// parameters that are no array or object, a method beside a result or beside an
// error that is not null, or another member. A message with two of these faults
// may draw either code. The answer goes under a null ID when jrpc2 refused the
// message's own ID or read none.
//
// The session ends at exit, at the end of the input, at a framing fault or at
// [Server.Close]. The server then takes no more messages and answers each request
// it already took, for at most five seconds. [Server.RunStdio] returns nil, or
// [ErrExitWithoutShutdown] when exit came before shutdown, which the yammm-lsp
// command maps to the protocol's exit code 1.
//
// # Markdown Embedded Blocks
//
// YAMMM code blocks in Markdown files (.md, .markdown) receive diagnostics,
// hover, completion, go-to-definition, and document symbols support. Each
// code block is analyzed in isolation as an independent schema. A block is
// text inside the document and no file, so it is a synthetic source, and no
// analysis asks the filesystem about it. Imports are not supported in markdown
// blocks and produce an E_IMPORT_NOT_ALLOWED diagnostic. A Markdown document
// at a path the resolver refuses is shown the refusal alone, in place of its
// blocks' diagnostics. Formatting is intentionally disabled for markdown files.
//
// # Module Root
//
// A configured module root is judged at each analysis, as the command line
// judges --module-root: a root that is not a directory the loader can open is
// a Fatal E_LOAD_IO_FAILURE on each .yammm document, and never a failed start.
// A Markdown block loads under a synthetic root, so no module root applies to it. With
// no configured root, the root is the nearest ancestor holding a yammm.mod
// marker, else the file's own directory: the command line's rule, so one schema
// gets one root. A workspace folder is no module root.
//
// # Architecture
//
// The root lsp package is a thin coordination layer. It holds the Server, the
// protocol lifecycle and the request handlers, which call the feature providers.
// State management is enforced at the compiler level via internal packages.
//
// The server consists of:
//   - Server: Main LSP server handling protocol lifecycle
//   - Feature providers: definition, hover, completion, symbols, formatting
//   - internal/workspace: Manages open documents and module roots, markdown lifecycle, analysis scheduling, per-entry snapshots, diagnostic publishing, and dependency tracking
//   - internal/docstate: Pure document types (.yammm overlays, text normalization, brace scanning) — true leaf, no internal imports
//   - internal/analysis: Wraps schema loading for import-aware analysis
//   - internal/completion: Completion provider (keywords, types, snippets, annotation names and their arguments)
//   - internal/definition: Go-to-definition provider
//   - internal/hover: Hover information provider
//   - internal/symbols: Symbol extraction and indexing
//   - internal/markdown: Code block extraction from Markdown
//   - internal/lsputil: URI/path conversion, UTF-16 position conversion, and the source texts of an analysis
//   - internal/lsperr: Sentinel errors that classify a logged failure
//   - internal/protocol: LSP protocol type definitions
//
// # Callers
//
// The package is internal to the module, and the yammm-lsp command is its one
// caller. That command applies a [Config]'s defaults, builds the [Server] with
// [NewServer], runs [Server.RunStdio], and calls [Server.Close] on SIGINT or
// SIGTERM.
//
// # CLI Usage
//
// The server is typically started via the yammm-lsp command:
//
//	yammm-lsp [options]
//
// The server communicates over stdio (implicit, no flag required).
//
// For debugging:
//
//	yammm-lsp --log-level debug --log-file /tmp/yammm-lsp.log
//
// # Limitations
//
// The server implements LSP 3.16, which does not support position encoding
// negotiation (added in LSP 3.17). The server reads a client's character position
// in UTF-16 code units, and writes one in those units when it holds the source's
// text and that text reaches the position's line. Otherwise a character
// position it writes counts runes.
//
// Documents must be opened (via textDocument/didOpen) before most LSP features
// work for that document. Specifically, hover, definition, completion,
// document symbols and formatting require the document to be open, since they
// read the analysis of the open document. Imported files referenced by an open
// document are loaded from disk automatically during analysis.
//
// Of the open documents that name one file, a link and its target among them,
// the first opened is the file's text for every analysis. When it closes, the
// next of them is analysed from its own text.
//
// A position counts characters in the text the client holds. For an open
// document that is the text the client sent, a leading byte order mark
// included. For an imported file read from disk it is the file's text without
// one leading byte order mark, which an editor decodes away when it opens the
// file.
//
// A document's URI is the client's name for it. The server reads it as a path
// by RFC 8089 when it analyses the document: an empty authority is a local
// path, and so is localhost, on Windows only before a drive letter. Another
// authority is a UNC path on Windows, file://localhost/C$/x included, and is
// refused elsewhere. An authority with a user, a port or a bracketed address is
// refused on every host, and so are a separator percent-encoded inside a segment
// (%2F, and %5C on Windows), a NUL byte and, on Windows, a raw backslash. Every
// diagnostic and location in an open document goes out under the URI the client
// sent, byte for byte. A file no open document names is written as a URI from its
// host path, file:///C:/... or file://host/share/... on Windows.
//
// Only file:// URIs are supported. Documents with other URI schemes (such as
// untitled:, vscode-notebook-cell://, or custom editor schemes) are silently
// ignored in textDocument/didOpen. Editors opening unsaved buffers should
// save to a temporary file first or use a file:// URI pointing to a temp file.
//
// # Thread Safety
//
// The [Server] handles concurrent LSP requests internally via the jrpc2
// server, which runs requests on concurrent goroutines and notifications in
// order. [Server.Close] ends the session as "# Lifecycle" states, and a
// [Server.RunStdio] called after Close reads nothing. One goroutine of a
// RunStdio that Close ended can stay in a read of the input until the input
// delivers or ends, and it drops what it reads.
//
// # Dependencies
//
//	internal/lsp  ──imports──▶  internal/format,
//	                            internal/lsp/internal/completion,
//	                            internal/lsp/internal/definition,
//	                            internal/lsp/internal/docstate,
//	                            internal/lsp/internal/hover,
//	                            internal/lsp/internal/lsputil,
//	                            internal/lsp/internal/protocol,
//	                            internal/lsp/internal/symbols,
//	                            internal/lsp/internal/workspace,
//	                            github.com/creachadair/jrpc2,
//	                            github.com/creachadair/jrpc2/channel,
//	                            github.com/creachadair/jrpc2/handler
//
// The server package itself holds the transport and the handler wiring, and
// reaches schema and diag through the internal sub-packages.
package lsp
