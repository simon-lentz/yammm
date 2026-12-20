package parse

import "github.com/simon-lentz/yammm/diag"

// The codes Parse raises, which package schema exports under their own names.
var (
	InvalidSyntax     = diag.NewCode("E_SYNTAX")
	InvalidConstraint = diag.NewCode("E_INVALID_CONSTRAINT")
	InvalidInvariant  = diag.NewCode("E_INVALID_INVARIANT")
	InvalidName       = diag.NewCode("E_INVALID_NAME")
)
