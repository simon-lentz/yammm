package yammmtest

// Must returns v, and panics when err is not nil. It is for a fixture value whose constructor cannot fail,
// such as Must(location.NewSourceID("test://a")).
func Must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
