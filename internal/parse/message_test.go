package parse_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/parse"
)

func TestInvalidNumberMessage(t *testing.T) {
	assert.Equal(t,
		`malformed numeric literal "0x10": numeric literals are decimal (hexadecimal and suffixed forms are not supported)`,
		parse.InvalidNumberMessage("0x10"))
}
