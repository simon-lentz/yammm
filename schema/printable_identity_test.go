package schema_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

const doesNotPrint = "holds a character that does not print"

// Every door of this package that mints a synthetic identity refuses a
// character that does not print: a root, a source key, an import key and a
// LoadString name.
func TestSyntheticIdentity_EveryDoorRefusesACharacterThatDoesNotPrint(t *testing.T) {
	t.Parallel()
	src := []byte("schema \"s\"\n\ntype A {\n\tid String primary\n}\n")
	for _, bad := range []string{"\u202e", "\u2066", "\u200e", "\x00", "\n"} {
		if _, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"a" + bad + ".yammm": src}, "a"+bad+".yammm",
				schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
		}); diagtest.Err(res) == nil || !strings.Contains(firstError(res), doesNotPrint) {
			t.Errorf("key %q: %s", bad, firstError(res))
		}
		if _, msg := loadUnderRoot(t, "embedded://a"+bad+"b"); !strings.Contains(msg, "invalid synthetic root") {
			t.Errorf("root %q: %s", bad, msg)
		}
		if _, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadString(t.Context(), string(src), "s"+bad+".yammm", schema.WithWarnings(warn))
		}); diagtest.Err(res) == nil || !strings.Contains(firstError(res), doesNotPrint) {
			t.Errorf("LoadString name %q: %s", bad, firstError(res))
		}
		// A control character is refused on the import path's text, before
		// the key it would make is judged.
		_, err := source.SyntheticImportKey("main.yammm", "./a"+bad+"b")
		if !errors.Is(err, location.ErrUnprintableSourceID) && (bad[0] >= 0x20 || err == nil || !strings.Contains(err.Error(), "control character")) {
			t.Errorf("SyntheticImportKey %q = %v", bad, err)
		}
	}
}
