package diagnostic

// Severity is how severe an [Issue] is. A lower value is more severe, and the zero Severity names none.
type Severity uint8

const (
	// Fatal is an unrecoverable condition. It and Error make the call that drew the issue fail.
	Fatal Severity = iota + 1

	// Error is a validation failure after which collection can continue.
	Error

	// Warning is a condition to correct in a target that is still usable.
	Warning

	Info

	Hint
)

// String returns the severity's name in lower case, which is part of the JSON wire format, or "unknown".
func (s Severity) String() string {
	//exhaustive:enforce
	switch s {
	case Fatal:
		return "fatal"
	case Error:
		return "error"
	case Warning:
		return "warning"
	case Info:
		return "info"
	case Hint:
		return "hint"
	default:
		return "unknown"
	}
}

// isFailure reports whether s is Fatal or Error, the severities a
// [ResultError] holds.
func (s Severity) isFailure() bool {
	return s == Fatal || s == Error
}

func (s Severity) isMoreSevereThan(other Severity) bool {
	return s < other
}
