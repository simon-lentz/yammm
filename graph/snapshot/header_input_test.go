package snapshot_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestHeaderReaders_ReadAHeaderOfAnySize(t *testing.T) {
	t.Parallel()
	// The 17 MiB header is read on one goroutine, and the detector multiplies each byte.
	raceskip.Skip(t)
	want := strings.Repeat("x", 17<<20)
	doc := makeSnapshotBytes(t, snapshot.WithMetadata(map[string]string{"big": want}))
	for _, r := range headerReaders {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			h, res := r.read(t, doc)
			require.Zero(t, res.Len(), "%s", res)
			assert.True(t, h.Metadata["big"] == want, "the value is not whole") //nolint:testifylint // a diff of 17 MiB
		})
	}
}

func TestReadHeader_ReadsThroughShortReads(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	data := makeSnapshotBytes(t)
	want, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	require.NoError(t, err)
	got, err := snapshot.ReadHeader(ctx, iotest.OneByteReader(bytes.NewReader(data)))
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

type errReader struct{ err error }

func (er *errReader) Read(_ []byte) (int, error) { return 0, er.err }

func TestReadHeader_ReaderErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want diagnostic.Code
	}{
		{"io.EOF", io.EOF, snapshot.E_SNAPSHOT_MALFORMED},
		{"io.ErrUnexpectedEOF", io.ErrUnexpectedEOF, snapshot.E_SNAPSHOT_MALFORMED},
		{"an error wrapping io.EOF", fmt.Errorf("gz: %w", io.EOF), snapshot.E_SNAPSHOT_MALFORMED},
		{"arbitrary I/O error", errors.New("synthetic disk failure"), snapshot.E_SNAPSHOT_IO},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, result := headerIssues(t, &errReader{err: tc.err})
			require.Error(t, diagnostictest.Err(result), "reader error should error")
			assert.Equal(t, tc.want == snapshot.E_SNAPSHOT_IO, errors.Is(diagnostictest.Err(result), tc.err), "the reader's error is the cause")
			var issues []diagnostic.Issue
			for issue := range result.Errors() {
				issues = append(issues, issue)
			}
			require.Len(t, issues, 1, "%s", tc.name)
			assert.Equal(t, tc.want, issues[0].Code(), "%s", tc.name)
			if tc.want == snapshot.E_SNAPSHOT_IO {
				assert.Equal(t, diagnostic.Fatal, issues[0].Severity(), "an I/O failure is Fatal")
				assert.Equal(t, "read header: "+tc.err.Error(), issues[0].Message())
				assert.Contains(t, issues[0].Details(), diagnostic.Detail{Key: diagnostic.DetailKeyDetail, Value: tc.err.Error()})
			}
		})
	}
}

// bytesThenErrors returns data with the first error, then each later error in turn with no data.
type bytesThenErrors struct {
	data []byte
	errs []error
}

func (r *bytesThenErrors) Read(p []byte) (int, error) {
	if len(r.errs) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	err := r.errs[0]
	r.errs = r.errs[1:]
	return n, err
}

func TestReadHeader_ReportsTheFirstReaderError(t *testing.T) {
	first, second := errors.New("first failure"), errors.New("second failure")
	r := &bytesThenErrors{data: []byte(`{"yammm_snapshot":`), errs: []error{first, second}}
	_, result := headerIssues(t, r)
	var got []string
	for issue := range result.Errors() {
		if issue.Code() == snapshot.E_SNAPSHOT_IO {
			got = append(got, issue.Message())
		}
	}
	assert.Equal(t, []string{"read header: first failure"}, got)
}
