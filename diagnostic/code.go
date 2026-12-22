package diagnostic

import "sync"

// Code is a stable identifier for an [Issue], which tools can match on when message text changes.
type Code struct {
	value string
}

// String returns the code's name, such as "E_CASE_COLLISION".
func (c Code) String() string {
	return c.value
}

// Error returns the code's name, as [Code.String] does. A Code is an error so that errors.Is(err, code) can
// read a [ResultError] by the codes it saw. No call returns a Code as an error.
func (c Code) Error() string {
	return c.value
}

// IsZero reports whether c is the zero Code, which no issue can carry.
func (c Code) IsZero() bool {
	return c.value == ""
}

var (
	mu       sync.Mutex
	registry = make(map[string]Code)
)

// NewCode registers a code and returns it. It panics on an empty value and on one already registered, so use
// a prefix of your own. Define a code as a package-level variable, so that it registers at program startup:
//
//	var E_MY_ERROR = diagnostic.NewCode("E_MY_ERROR")
func NewCode(value string) Code {
	if value == "" {
		panic("diagnostic.NewCode: empty code value")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[value]; dup {
		panic("diagnostic: duplicate code " + value)
	}
	c := Code{value: value}
	registry[value] = c
	return c
}

var (
	// E_INTERNAL indicates a broken invariant, which marks a library or CLI defect.
	E_INTERNAL = NewCode("E_INTERNAL")

	// E_CONTEXT_CANCELLED indicates the operation was cancelled via context.
	E_CONTEXT_CANCELLED = NewCode("E_CONTEXT_CANCELLED")
)
