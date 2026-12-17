package snapshot_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/snapread"
	"github.com/simon-lentz/yammm/snapshot"
)

// The document whose types table ends at the limit is read, and one a byte longer is refused.
func TestReadHeader_ReadsUpToMaxHeaderSizeAndNoFurther(t *testing.T) {
	t.Parallel()
	// The 16 MiB header is read on one goroutine, and the detector multiplies each byte.
	raceskip.Skip(t)
	ctx := t.Context()
	sized := func(pad int) []byte {
		return makeSnapshotBytes(ctx, t, snapshot.WithMetadata(map[string]string{"big": strings.Repeat("x", pad)}))
	}
	typesEnd := func(data []byte) int {
		at := bytes.Index(data, []byte(`"types":`))
		return at + bytes.IndexByte(data[at:], ']') + 1
	}
	pad := snapshot.MaxHeaderSize - typesEnd(sized(0))
	if data := sized(pad); typesEnd(data) != snapshot.MaxHeaderSize {
		t.Fatalf("the types table ends at %d, want %d", typesEnd(data), snapshot.MaxHeaderSize)
	}
	if _, err := snapshot.ReadHeader(ctx, bytes.NewReader(sized(pad))); err != nil {
		t.Errorf("a types table ending at MaxHeaderSize is refused: %s", err)
	}
	if _, res := diagtest.Issues(t, func() (*snapshot.Header, error) {
		return snapshot.ReadHeader(ctx, bytes.NewReader(sized(pad+1)))
	}); !strings.Contains(res.String(), "header exceeded MaxHeaderSize") {
		t.Errorf("a types table ending a byte past MaxHeaderSize: %s, want the cap's refusal", res)
	}
}

// A read stops at the cap whether or not the input goes on, and only an input that goes on is over it.
func TestReadHeader_ATruncationAtMaxHeaderSizeReadsAsOne(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	ctx := t.Context()
	data := makeSnapshotBytes(ctx, t, snapshot.WithMetadata(map[string]string{"big": strings.Repeat("x", snapshot.MaxHeaderSize)}))
	for length, want := range map[int]string{
		snapshot.MaxHeaderSize - 1: "unexpected EOF",
		snapshot.MaxHeaderSize:     "unexpected EOF",
		snapshot.MaxHeaderSize + 1: "header exceeded MaxHeaderSize",
	} {
		_, err := snapshot.ReadHeader(ctx, bytes.NewReader(data[:length]))
		if !errors.Is(err, diag.E_SNAPSHOT_MALFORMED) || !strings.Contains(err.Error(), want) {
			t.Errorf("a document cut to %d bytes: %v, want %q", length, err, want)
		}
	}
}

func TestUnmarshalWithHeader_ReturnsNoValueBesideAnError(t *testing.T) {
	t.Parallel()
	s := testSchema(t)
	data := makeSnapshotBytes(t.Context(), t)[:40]
	snap, h, err := snapread.UnmarshalWithHeader(t.Context(), data, s)
	if err == nil || h != nil || !snap.IsZero() {
		t.Errorf("UnmarshalWithHeader of a truncated document = (zero %t, %#v, %v), want (the zero Snapshot, nil, an error)", snap.IsZero(), h, err)
	}
}
