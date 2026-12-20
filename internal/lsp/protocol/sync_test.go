package protocol_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func TestExtractFullSyncText_ReadsTheLastWholeDocumentChange(t *testing.T) {
	t.Parallel()
	const part = `{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}},"text":"part"}`
	for _, tt := range []struct {
		name, changes, want string
		ok                  bool
	}{
		{"one whole text", `[{"text":"a"}]`, "a", true},
		{"the last of two", `[{"text":"a"},{"text":"b"}]`, "b", true},
		{"a whole text before a part", `[{"text":"a"},` + part + `]`, "a", true},
		{"an empty text", `[{"text":""}]`, "", true},
		{"a null range", `[{"range":null,"text":"a"}]`, "a", true},
		{"a part alone", `[` + part + `]`, "", false},
		{"no change", `[]`, "", false},
	} {
		var changes []protocol.ContentChange
		require.NoError(t, json.Unmarshal([]byte(tt.changes), &changes), tt.name)
		text, ok := protocol.ExtractFullSyncText(changes)
		assert.Equal(t, tt.want, text, tt.name)
		assert.Equal(t, tt.ok, ok, tt.name)
	}
}
