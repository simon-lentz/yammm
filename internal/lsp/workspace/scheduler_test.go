package workspace

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/simon-lentz/yammm/internal/lsp/testutil"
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

// Shutdown cancels a request's analysis and returns once it has ended and left the scheduler.
func TestRequest_ShutdownWaitsForTheAnalysis(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ws := NewWorkspace(testutil.DiscardLogger(), Config{})
		var ended atomic.Bool
		go request(context.Background(), ws.sched, requestKey{uri: "file:///test.yammm"}, func(ctx context.Context) (struct{}, bool) {
			<-ctx.Done()
			time.Sleep(time.Second)
			ended.Store(true)
			return struct{}{}, false
		})
		synctest.Wait()

		ws.Shutdown()
		if !ended.Load() {
			t.Error("Shutdown returned before the request's analysis ended")
		}
		if len(ws.sched.requests) != 0 {
			t.Error("an ended request analysis stayed in the scheduler")
		}
	})
}

// The last request to leave an analysis cancels it, and removes it so that it runs for no later request.
func TestRequest_TheLastRequestToLeaveCancelsTheAnalysis(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ws := NewWorkspace(testutil.DiscardLogger(), Config{})
		defer ws.Shutdown()
		var cancelled atomic.Bool
		ctx, leave := context.WithCancel(context.Background())
		go request(ctx, ws.sched, requestKey{uri: "file:///test.yammm"}, func(ctx context.Context) (struct{}, bool) {
			<-ctx.Done()
			cancelled.Store(true)
			return struct{}{}, false
		})
		synctest.Wait()

		leave()
		synctest.Wait()
		if !cancelled.Load() {
			t.Error("the analysis ran on after its last request left")
		}
	})
}

// A request after every request for its key left starts a fresh analysis, and does not wait on the one they
// left.
func TestRequest_ARequestAfterEveryRequestLeftStartsAFreshAnalysis(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ws := NewWorkspace(testutil.DiscardLogger(), Config{})
		defer ws.Shutdown()
		key := requestKey{uri: "file:///test.yammm"}
		release := []chan struct{}{make(chan struct{}), make(chan struct{})}
		var calls atomic.Int32
		analyze := func(context.Context) (int32, bool) {
			n := calls.Add(1)
			<-release[n-1]
			return n, true
		}
		ctx, leave := context.WithCancel(context.Background())
		go request(ctx, ws.sched, key, analyze)
		synctest.Wait()
		leave()
		synctest.Wait()

		answered := make(chan int32, 1)
		go func() {
			n, _ := request(context.Background(), ws.sched, key, analyze)
			answered <- n
		}()
		synctest.Wait()
		close(release[0])
		synctest.Wait()
		if len(ws.sched.requests) != 1 {
			t.Error("the analysis that was left removed the fresh one")
		}
		close(release[1])
		if n := <-answered; n != 2 {
			t.Errorf("the request was answered by analysis %d, want the fresh analysis 2", n)
		}
	})
}

// An analysis whose every request left while it waited for a slot never starts.
func TestRequest_AnAnalysisLeftWhileItWaitsForASlotNeverStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ws := NewWorkspace(testutil.DiscardLogger(), Config{})
		defer ws.Shutdown()
		for range maxConcurrentAnalysis {
			ws.sched.sem <- struct{}{}
		}
		var calls atomic.Int32
		ctx, leave := context.WithCancel(context.Background())
		go request(ctx, ws.sched, requestKey{uri: "file:///test.yammm"}, func(context.Context) (struct{}, bool) {
			calls.Add(1)
			return struct{}{}, true
		})
		synctest.Wait()
		leave()
		synctest.Wait()

		for range maxConcurrentAnalysis {
			<-ws.sched.sem
		}
		synctest.Wait()
		if n := calls.Load(); n != 0 {
			t.Errorf("an analysis no request waits for started %d times", n)
		}
	})
}
