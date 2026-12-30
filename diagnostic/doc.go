// Package diagnostic provides the structured diagnostics that schema loading, instance validation, graph
// building, snapshots and the Neo4j packages report.
//
// An [Issue] holds a stable [Code], a message and its location as data: a [location.Span], an instance path,
// or both. A [Collector] gathers issues, and a [Result] is its immutable, sorted snapshot. The set of codes
// is open: each package, and a consumer, declares the codes it reports through [NewCode]. This package declares
// [E_INTERNAL] and [E_CONTEXT_CANCELLED], which belong to no one package.
//
// # Failures
//
// A YAMMM operation that can fail returns (T, error), and one that produces no value returns an error alone.
// A lookup whose caller needs no reason, such as instance.Validator.PrimaryKeyOf, returns false as its last
// value. A failure that draws issues is one *[ResultError] holding the Fatal and Error issues the call drew,
// and the call returns the zero T beside it unless its doc states a partial value. errors.Is finds the
// [Issue.Cause] of each, so a cancelled call's error matches its context's. An option a call does not take, or
// a value outside an option's domain, is a plain error, as is any failure of a call that draws no issues, such
// as neo4j.ParseConstraints.
//
// A call that can draw an issue below failure severity takes a WithWarnings option in its package's Option
// type. The callback receives each such issue on the calling goroutine, before the call returns, in the order
// found. With no callback the issues are discarded.
//
//	s, err := schema.Load(ctx, "schema.yammm", schema.WithWarnings(func(i diagnostic.Issue) {
//	    log.Print(i)
//	}))
//	if re, ok := errors.AsType[*diagnostic.ResultError](err); ok {
//	    for issue := range re.Result.Issues() {
//	        log.Print(issue)
//	    }
//	}
//	if errors.Is(err, schema.E_IMPORT_CYCLE) {
//	    return err
//	}
//
// An operation that draws issues collects them and returns the collector's error:
//
//	c := diagnostic.NewCollector(diagnostic.NoLimit)
//	c.Collect(issue)
//	return c.Err()
//
// # Severity
//
// [Severity] lives on the Issue, so a code's prefix is a convention. W_ marks a code raised at Warning, save
// W_SNAPSHOT_UNRESOLVED_REQUIRED, which takes the severity snapshot.WithRevalidation is given. Every other
// code takes E_, and one such as E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM is raised at more than one severity.
// Every producer raises E_INTERNAL at Fatal.
//
// # Rendering
//
// [Renderer] writes text, with optional source excerpts and ANSI colors, and JSON in a stable wire format.
// Text output, and [Result.String], write a C0 control other than a tab, DEL, a C1 control or a bidirectional
// control as a visible glyph: a C0 control as its Control Pictures glyph, DEL as U+2421, the rest as U+FFFD.
// A byte that is not valid UTF-8 shows as U+FFFD. So schema or document text cannot forge a second diagnostic
// line or act on the terminal. JSON output keeps the text's own bytes, but encoding/json writes a byte that
// is not valid UTF-8 as U+FFFD.
//
// [Renderer.FormatResultJSON] writes an object that holds "issues", and "limitReached" and "droppedCount"
// when issues were dropped. An issue holds "severity", "code" and "message", and each of these when it has
// one: "span", "sourceName", "path", "hint", "related" and "details". A span holds "source", "start" and
// "end". A position holds "line", "column" and "offset", with no "offset" when it is unknown. A related entry
// holds "message", and a "span", a "sourceName" and a "path" as an issue does. A detail holds "key" and
// "value".
package diagnostic
