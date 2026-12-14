package instance

import (
	"runtime"
	"strconv"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagbuild"
)

// buildFault is one fault and the program counter of the call that made it, zero when unknown. Keeping the
// counter and not its text spares each call an allocation.
type buildFault struct {
	issue    diag.Issue
	callerPC uintptr
}

// render returns the fault's issue, its message led by the call site, when known, and the type's name.
func (f buildFault) render(typeName string) diag.Issue {
	lead := diag.CutValue(typeName) + ": "
	if caller := symbolizePC(f.callerPC); caller != "" {
		lead = caller + ": " + lead
	}
	return diagbuild.Rebuild(f.issue, f.issue.Severity(), lead+f.issue.Message()).Build()
}

// capturePC returns the program counter of the user's call to a SchemaBuilder method. That method must call
// it directly: a helper between them shifts the reported line.
func capturePC() uintptr {
	var pcs [1]uintptr
	const userFrameSkip = 3
	if runtime.Callers(userFrameSkip, pcs[:]) == 0 {
		return 0
	}
	return pcs[0]
}

// symbolizePC returns the "file:line" of a [capturePC] result, or "" for zero. It uses runtime.CallersFrames
// because runtime.Callers records return addresses, which runtime.FuncForPC would place one line late.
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
