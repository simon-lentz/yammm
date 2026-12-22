package parse

import "github.com/simon-lentz/yammm/diagnostic"

// The codes Parse raises, which package schema exports under their own names.
var (
	InvalidSyntax     = diagnostic.NewCode("E_SYNTAX")
	InvalidConstraint = diagnostic.NewCode("E_INVALID_CONSTRAINT")
	InvalidInvariant  = diagnostic.NewCode("E_INVALID_INVARIANT")
	InvalidName       = diagnostic.NewCode("E_INVALID_NAME")
)
