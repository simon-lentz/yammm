package workspace

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
)

// The second schedule replaces the entry while the first analysis runs. The first one's cleanup must leave
// the newer entry, and the newer one must remove itself.
func TestSchedule_StaleCallbackPreservesNewerEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ws := NewWorkspace(testutil.DiscardLogger(), Config{})
		defer ws.Shutdown()

		uri := "file:///test.yammm"
		started := make(chan struct{})
		release := make(chan struct{})
		var completed atomic.Int32

		ws.sched.schedule(uri, func(_ context.Context, _ string) {
			close(started)
			<-release
			completed.Add(1)
		})

		time.Sleep(DefaultDebounceDelay)
		<-started

		ws.sched.schedule(uri, func(_ context.Context, _ string) {
			completed.Add(1)
		})
		ws.sched.debounceMu.Lock()
		newer := ws.sched.debounces[uri]
		ws.sched.debounceMu.Unlock()
		if newer == nil {
			t.Fatal("reschedule should have installed a pending entry")
		}

		close(release)
		synctest.Wait()

		ws.sched.debounceMu.Lock()
		current := ws.sched.debounces[uri]
		ws.sched.debounceMu.Unlock()
		if current != newer {
			t.Fatalf("stale callback cleanup removed the newer entry: got %p, want %p", current, newer)
		}

		time.Sleep(DefaultDebounceDelay)
		synctest.Wait()

		ws.sched.debounceMu.Lock()
		_, pending := ws.sched.debounces[uri]
		ws.sched.debounceMu.Unlock()
		if pending {
			t.Error("completed entry should have removed itself from the debounce map")
		}
		if got := completed.Load(); got != 2 {
			t.Errorf("completed analyses = %d, want 2", got)
		}
	})
}

func TestSchedule_DebounceCoalescesBeforeTimerFires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ws := NewWorkspace(testutil.DiscardLogger(), Config{})
		defer ws.Shutdown()

		uri := "file:///test.yammm"
		var first, second atomic.Int32

		ws.sched.schedule(uri, func(_ context.Context, _ string) { first.Add(1) })
		time.Sleep(DefaultDebounceDelay / 2)
		ws.sched.schedule(uri, func(_ context.Context, _ string) { second.Add(1) })

		time.Sleep(DefaultDebounceDelay)
		synctest.Wait()

		if got := first.Load(); got != 0 {
			t.Errorf("superseded analysis ran %d times, want 0", got)
		}
		if got := second.Load(); got != 1 {
			t.Errorf("latest analysis ran %d times, want 1", got)
		}
	})
}
