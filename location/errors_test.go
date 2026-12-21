package location_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/location"
)

func TestSentinels_ReturnedByTheirConstructors(t *testing.T) {
	t.Parallel()

	sentinels := []error{
		location.ErrEmptySourceID,
		location.ErrAbsolutePathSourceID,
		location.ErrEmptyPath,
		location.ErrInvalidUTF8Path,
		location.ErrUnprintableSourceID,
	}
	const bad = "caf\xff.yammm"
	resolve := func(p string) (location.SourceID, error) {
		id, _, err := location.ResolveSourcePath(p)
		return id, err
	}

	rows := []struct {
		name string
		call func() (location.SourceID, error)
		want error
	}{
		{"ResolveSourcePath refuses invalid UTF-8", func() (location.SourceID, error) { return resolve(bad) }, location.ErrInvalidUTF8Path},
		{"ResolveSourcePath refuses an empty path", func() (location.SourceID, error) { return resolve("") }, location.ErrEmptyPath},
		{"SourceIDFromPath refuses an empty path", func() (location.SourceID, error) { return location.SourceIDFromPath("") }, location.ErrEmptyPath},
		{"SourceIDFromPath refuses invalid UTF-8", func() (location.SourceID, error) { return location.SourceIDFromPath(bad) }, location.ErrInvalidUTF8Path},
		{"NewSourceID refuses an empty name", func() (location.SourceID, error) { return location.NewSourceID("") }, location.ErrEmptySourceID},
		{"NewSourceID refuses an absolute path", func() (location.SourceID, error) { return location.NewSourceID("/absolute") }, location.ErrAbsolutePathSourceID},
		{"NewSourceID refuses invalid UTF-8", func() (location.SourceID, error) { return location.NewSourceID("inline:" + bad) }, location.ErrInvalidUTF8Path},
		{"NewSourceID refuses a character that does not print", func() (location.SourceID, error) { return location.NewSourceID("inline:a\nb") }, location.ErrUnprintableSourceID},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			id, err := row.call()
			require.ErrorIs(t, err, row.want)
			assert.True(t, id.IsZero())
			var matched []error
			for _, s := range sentinels {
				if errors.Is(err, s) {
					matched = append(matched, s)
				}
			}
			assert.Len(t, matched, 1, "%v matches %v", err, matched)
		})
	}
}
