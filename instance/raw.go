package instance

// RawInstance is one instance before validation.
type RawInstance struct {
	// Properties holds each property's value under its declared name and each relation's under its field
	// name. A key in any other case is an unknown field.
	Properties map[string]any

	// Provenance places the instance's diagnostics. The zero value gives them no source.
	Provenance Provenance
}
