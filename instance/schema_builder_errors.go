package instance

import (
	"fmt"
	"runtime"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnosticbuild"
)

// buildFault is one fault and the program counter of the call that made it. Keeping the counter and not its
// text spares each call an allocation.
type buildFault struct {
	issue    diagnostic.Issue
	callerPC uintptr
}

// render returns the fault's issue, its message led by the call site and the type's name. It reads the counter
// through runtime.CallersFrames, since runtime.FuncForPC would place a return address one line late.
func (f buildFault) render(typeName string) diagnostic.Issue {
	call, _ := runtime.CallersFrames([]uintptr{f.callerPC}).Next()
	message := fmt.Sprintf("%s:%d: %s: %s", call.File, call.Line, diagnostic.CutValue(typeName), f.issue.Message())
	return diagnosticbuild.Rebuild(f.issue, f.issue.Severity(), message).Build()
}

// capturePC returns the program counter of the user's call to a SchemaBuilder method. That method must call
// it directly: a helper between them shifts the reported line.
func capturePC() uintptr {
	var pcs [1]uintptr
	const userFrameSkip = 3
	runtime.Callers(userFrameSkip, pcs[:])
	return pcs[0]
}
