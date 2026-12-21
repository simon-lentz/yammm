package snapshot

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/simon-lentz/yammm/diagnostic"
)

// verifyIntegrity returns zero when the caller skips the check. A header that holds no hash is a mismatch.
func (sd *streamDecoder) verifyIntegrity() IntegrityStatus {
	if sd.loadCfg.skipIntegrityCheck {
		return 0
	}

	// The header decoded as an object, so a miss means it has no integrity_hash.
	prefix, suffix, ok := integrityHashSpans(sd.data)
	if !ok || sd.header.IntegrityHash == "" {
		issue := diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_INTEGRITY_MISMATCH,
			"integrity_hash holds no hash, so nothing attests the document's content").
			WithDetail(diagnostic.DetailKeyExpectedHash, "")
		if ok {
			issue = issue.WithDetail(diagnostic.DetailKeyGotHash, sha256Sum(prefix, emptyJSONString, suffix))
		}
		sd.collector.Collect(issue.
			WithHint("a writer stores the hash it computed; skip the check to read an unsigned document").
			Build())
		return IntegrityMismatch
	}

	h := sha256Sum(prefix, emptyJSONString, suffix)
	if h != sd.header.IntegrityHash {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_INTEGRITY_MISMATCH,
			"integrity hash does not match document content").
			WithDetail(diagnostic.DetailKeyExpectedHash, sd.header.IntegrityHash).
			WithDetail(diagnostic.DetailKeyGotHash, h).
			WithHint("the file may be corrupted, truncated, or modified").
			Build())
		return IntegrityMismatch
	}

	return IntegrityOK
}

// emptyJSONString is the integrity_hash value the canonical form carries.
var emptyJSONString = []byte(`""`)

// integrityHashSpans returns the bytes on either side of the header's integrity_hash value. It reads the
// members by name, since a schema name or a metadata key can hold the same bytes.
func integrityHashSpans(data []byte) (prefix, suffix []byte, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	// The document's brace, the header's name and the header's brace.
	for range 3 {
		if _, err := dec.Token(); err != nil {
			return nil, nil, false
		}
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil, nil, false
		}
		var member json.RawMessage
		if err := dec.Decode(&member); err != nil {
			return nil, nil, false
		}
		if name == "integrity_hash" {
			end := dec.InputOffset()
			return data[:end-int64(len(member))], data[end:], true
		}
	}
	return nil, nil, false
}

func sha256Sum(segments ...[]byte) string {
	h := sha256.New()
	for _, seg := range segments {
		h.Write(seg)
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil))
}
