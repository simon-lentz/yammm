// Package lsp implements a Language Server Protocol (LSP) 3.16 server for YAMMM schema files and YAMMM code
// blocks in Markdown documents, over JSON-RPC 2.0 on stdio. The yammm lsp command is its one caller.
//
// # Transport
//
// Each message is a header and a body. Header fields are read by name in any case, and an unknown field is
// ignored. A header line is at most 4096 bytes. Content-Length is required, given once, and digits alone from
// 0 to 2147483647.
//
// Content-Type is optional and given at most once. A message with a charset other than UTF-8 is refused
// and the session goes on: the client's answer to a request the server sent fails that request with
// InvalidRequest, any other message with an ID or a batch draws InvalidRequest, and the rest are dropped. Any
// other fault in a header, or an input that ends inside a message, ends the session: [Server.RunStdio]
// returns the fault.
//
// # Lifecycle
//
// The server judges each message against the session's state when it arrives:
//
//   - Before initialize, a request draws ServerNotInitialized (-32002).
//   - From initialize's arrival until its answer is written, the server reads no further message.
//   - An initialize answered with an error returns the session to uninitialized. Another initialize draws
//     InvalidRequest.
//   - After shutdown, every request draws InvalidRequest.
//   - Before initialize and after shutdown, every notification but exit is dropped. A notification named
//     initialize or shutdown is dropped in every state.
//   - A message whose ID is that of a message not yet answered draws InvalidRequest and moves no state.
//   - The client's answer to a request the server sent goes to that request, whatever its ID.
//   - A batch draws InvalidRequest, since the protocol sends one message a frame.
//
// The server reads each message with jrpc2's own parse, so a message jrpc2 refuses moves no state, and jrpc2
// answers it.
//
// $/cancelRequest cancels the request it names, which is answered RequestCancelled (-32800) unless its answer
// is already written. A handler that panics is answered InternalError (-32603), and ends the session with an
// error, since the panic may have left the server's state broken.
//
// The session ends at exit, at the end of the input, at a framing fault, at a write the client does not take
// or at [Server.Close]. The server then takes no more messages and answers each request it already took, for at most five seconds.
// [Server.RunStdio] returns nil, or [ErrExitWithoutShutdown] when exit came before shutdown.
//
// # Documents
//
// The language ID a document is opened with decides how it is read: yammm as a schema, markdown for its yammm
// code blocks. A document of any other language is ignored.
//
// The features read the analysis of an open document, and an imported file that is not open is read from
// disk. Of the open documents that name one file, a link and its target among them, the first opened is the
// file's text for every analysis.
//
// A request about a document waits for the analysis of its current text. The outline and navigation within a
// file read the text as parsed, so they survive an error in it or in its imports. Hover and a name another
// file declares need the load to succeed. Markdown hover and completion snippets are sent whatever the client
// declares it supports.
//
// Only file:// URIs are supported, and a document under another scheme is ignored. A URI is read as a path by
// RFC 8089 when the document is analysed. Every diagnostic and location in an open document goes out under
// the URI the client sent, byte for byte.
//
// A character position counts UTF-16 code units in the text the client holds: an open document's text as
// sent, and an imported file's without one leading byte order mark. A position the server writes counts runes
// when it does not hold the source's text.
//
// # Markdown blocks
//
// The blocks are the fenced code blocks GitHub reads whose info string's first word is yammm, in any case. Each is
// analysed alone, as a synthetic source that reaches no filesystem, and one that does not start with a schema
// declaration is given one. An import in a block is an E_IMPORT_NOT_ALLOWED error. A Markdown document at a
// path the resolver refuses is shown the refusal alone, and Markdown documents are not formatted. A client that
// registers formatting dynamically is offered it for yammm documents alone.
//
// # Module root
//
// A configured module root is judged at each analysis, so a root the loader cannot open is a Fatal
// E_LOAD_IO_FAILURE on each .yammm document, and never a failed start. With no configured root, the root is
// the nearest ancestor holding a yammm.mod marker, else the file's own directory. A workspace folder is no
// module root.
package lsp
