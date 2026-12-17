package instance_test

import (
	"github.com/simon-lentz/yammm/instance"
)

// helperTripBogusProperty is in its own file, so that a caller-locator test can assert which file the error
// names.
func helperTripBogusProperty(b *instance.SchemaBuilder) {
	b.Property("bogus_helper_field", 1)
}
