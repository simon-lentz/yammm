package parse

import "testing"

const invalidNumberWording = `malformed numeric literal "0x10": numeric literals are decimal ` +
	`(hexadecimal and suffixed forms are not supported)`

func TestInvalidNumberMessage_WordingIsPinned(t *testing.T) {
	if got := InvalidNumberMessage("0x10"); got != invalidNumberWording {
		t.Errorf("InvalidNumberMessage =\n %q\nwant\n %q", got, invalidNumberWording)
	}
}
