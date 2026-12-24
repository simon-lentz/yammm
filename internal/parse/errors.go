package parse

import "github.com/simon-lentz/yammm/diagnostic"

// The codes [Parse] raises, which package schema exports.
var (
	E_SYNTAX             = diagnostic.NewCode("E_SYNTAX")
	E_INVALID_CONSTRAINT = diagnostic.NewCode("E_INVALID_CONSTRAINT")
	E_INVALID_INVARIANT  = diagnostic.NewCode("E_INVALID_INVARIANT")
	E_INVALID_NAME       = diagnostic.NewCode("E_INVALID_NAME")
)
