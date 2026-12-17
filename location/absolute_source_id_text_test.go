package location

import (
	"errors"
	"strconv"
	"testing"
)

// absoluteStart is what the refusal says after the identifier.
const absoluteStart = "; it starts as a file-backed source's path does: with a slash, two backslashes, or a drive letter, a colon and a separator"

func TestNewSourceID_TheAbsoluteRefusalStatesTheStarts(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"/abs.yammm", "//unc/x", `\\srv\share`, "C:/x.yammm", `c:\x.yammm`} {
		_, err := NewSourceID(id)
		if !errors.Is(err, ErrAbsolutePathSourceID) {
			t.Errorf("NewSourceID(%q) = %v, want ErrAbsolutePathSourceID", id, err)
			continue
		}
		want := ErrAbsolutePathSourceID.Error() + ": " + strconv.Quote(id) + absoluteStart
		if err.Error() != want {
			t.Errorf("NewSourceID(%q):\n got %s\nwant %s", id, err, want)
		}
	}
}
