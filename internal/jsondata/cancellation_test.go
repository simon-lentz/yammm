package jsondata

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/diag"
)

// A caller that tests HasFatal to learn whether the run finished must read true.
func TestParse_CancelledContextIsFatal(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	doc := []byte(`{"Alpha":[{"id":"k1"}],"Beta":[{"id":"k2"}]}`)
	_, res := Parse(ctx, yammmtest.Must(location.NewSourceID("c.json")), doc)

	if !res.HasFatal() {
		t.Fatalf("a cancelled parse reported no Fatal issue: %s", res.String())
	}
	var found bool
	for iss := range res.Issues() {
		if iss.Code() == diag.E_CONTEXT_CANCELLED {
			found = true
			if iss.Severity() != diag.Fatal {
				t.Errorf("E_CONTEXT_CANCELLED at %v, want Fatal", iss.Severity())
			}
		}
	}
	if !found {
		t.Errorf("no E_CONTEXT_CANCELLED issue: %s", res.String())
	}
}

// cancelAfterPolls reports itself cancelled from its n-th Err poll on, so a parse can be stopped at a chosen
// key.
type cancelAfterPolls struct {
	mu    sync.Mutex
	polls int
	after int
}

func (c *cancelAfterPolls) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *cancelAfterPolls) Done() <-chan struct{}       { return nil }
func (c *cancelAfterPolls) Value(any) any               { return nil }

func (c *cancelAfterPolls) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.polls++
	if c.polls >= c.after {
		return context.Canceled
	}
	return nil
}

// A parse cancelled before it starts keeps nothing, which is what an empty document returns.
func TestParse_CancelledParseKeepsWhatItRead(t *testing.T) {
	t.Parallel()

	const keys = 50
	var sb strings.Builder
	sb.WriteString(`{`)
	for i := range keys {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `"T%d":[{"id":"k"}]`, i)
	}
	sb.WriteString(`}`)

	// Live for the first three polls.
	ctx := &cancelAfterPolls{after: 4}
	got, res := Parse(ctx, yammmtest.Must(location.NewSourceID("c.json")), []byte(sb.String()))

	if !res.HasFatal() {
		t.Fatalf("a cancelled parse reported no Fatal issue: %s", res.String())
	}
	if len(got) == 0 {
		t.Fatal("a cancelled parse kept nothing, want the keys it read")
	}
	if len(got) >= keys {
		t.Errorf("a cancelled parse kept %d of %d keys, want it to stop short", len(got), keys)
	}
}

// A key that yields no entry is read as much as one that does.
func TestParse_CancelledParseCountsTheKeysItRead(t *testing.T) {
	t.Parallel()
	doc := []byte(`{"a b": [], "Person": 5, "Person": [], "Company": []}`)
	// Live for three polls: the refused name, the value that is not an array and the repeated key are read.
	_, res := Parse(&cancelAfterPolls{after: 4}, yammmtest.Must(location.NewSourceID("c.json")), doc)
	var msg string
	for iss := range res.Issues() {
		if iss.Code() == diag.E_CONTEXT_CANCELLED {
			msg = iss.Message()
			// The parse stopped between keys, not at a byte.
			if iss.HasSpan() {
				t.Errorf("the cancellation carries a span, %v", iss.Span())
			}
		}
	}
	if want := "json parse cancelled after 3 top-level keys"; msg != want {
		t.Errorf("message %q, want %q", msg, want)
	}
}

func TestParse_ACancellationReadsAsTheContextsError(t *testing.T) {
	t.Parallel()
	yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error {
		_, res := Parse(ctx, yammmtest.Must(location.NewSourceID("c.json")), []byte(`{"Alpha":[{"id":"k1"}],"Beta":[{"id":"k2"}]}`))
		return diagtest.Err(res)
	})
}
