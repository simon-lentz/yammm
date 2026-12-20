package protocol_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func TestIntegerOrString(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		wire  string
		value any
	}{
		{"0", protocol.Integer(0)},
		{"-1", protocol.Integer(-1)},
		{`"E_SYNTAX"`, "E_SYNTAX"},
		{`""`, ""},
		{"1.5", 1.5},
	} {
		written, err := json.Marshal(protocol.IntegerOrString{Value: tt.value})
		require.NoError(t, err, tt.wire)
		assert.Equal(t, tt.wire, string(written))

		var read protocol.IntegerOrString
		require.NoError(t, json.Unmarshal([]byte(tt.wire), &read), tt.wire)
		assert.Equal(t, tt.value, read.Value, tt.wire)
	}
}
