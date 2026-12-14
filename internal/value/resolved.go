package value

// Resolved is a foreign-key component whose reader judged the address it names: the validator stores Value as
// the target key's component and judges it no further.
type Resolved struct {
	Value any
}
