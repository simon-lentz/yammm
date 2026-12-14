package instance

import (
	"runtime"
	"strconv"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagbuild"
)

// buildFault is one fault and the program counter of the call that made it,
// zero when unknown. Keeping the counter, not its text, spares each call an
// allocation.
type buildFault struct {
	issue    diag.Issue
	callerPC uintptr
}

// render returns the fault's issue, its message led by the call site, when
// known, and the type's name.
func (f buildFault) render(typeName string) diag.Issue {
	lead := diag.CutValue(typeName) + ": "
	if caller := symbolizePC(f.callerPC); caller != "" {
		lead = caller + ": " + lead
	}
	return diagbuild.Rebuild(f.issue, f.issue.Severity(), lead+f.issue.Message()).Build()
}

// capturePC returns the program counter of the call site one level above the
// SchemaBuilder method that invoked it — i.e. the user's source line.
//
// Frame math, following runtime.Callers's "0 identifies Callers itself"
// semantics: 0 = runtime.Callers, 1 = capturePC, 2 = the SchemaBuilder method,
// 3 = user code. Every caller must therefore invoke this DIRECTLY from the
// public builder method; routing it through a helper shifts the attributed
// line with no compile-time signal. A zero return means the stack was too
// shallow to recover (vanishingly rare in practice; a benign degradation).
//
// Only the stack walk happens here. Resolving the PC to a file and line costs
// three allocations and roughly half the total latency, and on the success path
// — the overwhelmingly common case — the result is discarded unread, so that
// half is deferred to [symbolizePC] on the error-render path. PCs stay
// resolvable for the life of the process, so deferring is safe.
func capturePC() uintptr {
	var pcs [1]uintptr
	const userFrameSkip = 3
	if runtime.Callers(userFrameSkip, pcs[:]) == 0 {
		return 0
	}
	return pcs[0]
}

// symbolizePC resolves a PC captured by [capturePC] to "file:line", returning
// "" for the zero PC.
//
// It must resolve through runtime.CallersFrames, never runtime.FuncForPC:
// runtime.Callers records RETURN addresses, and CallersFrames applies the
// pc-1 adjustment that maps one back to the calling instruction. FuncForPC
// does not, so it would silently attribute the line following the call —
// off-by-one in the common case, and the wrong function entirely when a call
// is the last instruction of one.
func symbolizePC(pc uintptr) string {
	if pc == 0 {
		return ""
	}
	frame, _ := runtime.CallersFrames([]uintptr{pc}).Next()
	if frame.File == "" {
		return ""
	}
	return frame.File + ":" + strconv.Itoa(frame.Line)
}
