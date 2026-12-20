package neo4j

import (
	"testing"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
)

func TestReadSession(t *testing.T) {
	t.Parallel()
	assert.Equal(t, neo4j.SessionConfig{DatabaseName: "analytics", AccessMode: neo4j.AccessModeRead}, readSession("analytics"))
}
