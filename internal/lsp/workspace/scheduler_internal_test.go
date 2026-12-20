package workspace

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const scheduled = "file:///test.yammm"

func newTestScheduler(t *testing.T) *analysisScheduler {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	s := newAnalysisScheduler(slog.New(slog.DiscardHandler), ctx, cancel, 0)
	t.Cleanup(s.shutdown)
	return s
}

// pending returns the schedule in place for [scheduled], or nil.
func pending(s *analysisScheduler) *debounceEntry {
	s.debounceMu.Lock()
	defer s.debounceMu.Unlock()
	return s.debounces[scheduled]
}

// A schedule made while the analysis of an earlier one runs cancels that analysis and stays in place when it
// ends.
func TestSchedule_AnEarlierAnalysisThatEndsLeavesTheLaterSchedule(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newTestScheduler(t)
		release := make(chan struct{})
		var cancelled error
		s.schedule(scheduled, func(ctx context.Context, _ string) {
			<-release
			cancelled = ctx.Err()
		})
		time.Sleep(DefaultDebounceDelay)
		synctest.Wait()

		var ran int
		s.schedule(scheduled, func(context.Context, string) { ran++ })
		later := pending(s)
		close(release)
		synctest.Wait()
		require.ErrorIs(t, cancelled, context.Canceled)
		assert.Same(t, later, pending(s))

		time.Sleep(DefaultDebounceDelay)
		synctest.Wait()
		assert.Equal(t, 1, ran)
		assert.Nil(t, pending(s), "an analysis that ended stays in the scheduler")
	})
}

func TestSchedule_ThePendingAnalysisIsReplacedOrCancelled(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newTestScheduler(t)
		var ran []string
		run := func(name string) func(context.Context, string) {
			return func(context.Context, string) { ran = append(ran, name) }
		}
		s.schedule(scheduled, run("cancelled"))
		s.cancelPending(scheduled)
		assert.Nil(t, pending(s))
		s.schedule(scheduled, run("replaced"))
		time.Sleep(DefaultDebounceDelay - 1)
		s.schedule(scheduled, run("last"))
		s.schedule("file:///other.yammm", run("cancelled"))
		s.cancelPending("file:///other.yammm")
		time.Sleep(DefaultDebounceDelay)
		synctest.Wait()
		assert.Equal(t, []string{"last"}, ran)

		s.schedule(scheduled, run("after shutdown"))
		s.shutdown()
		s.schedule(scheduled, run("after shutdown"))
		time.Sleep(DefaultDebounceDelay)
		synctest.Wait()
		assert.Equal(t, []string{"last"}, ran)
	})
}

// An analysis that waits for a slot ends with its schedule, and takes none.
func TestSchedule_AnAnalysisThatWaitsForASlot(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newTestScheduler(t)
		for range maxConcurrentAnalysis {
			s.sem <- struct{}{}
		}
		var ran []string
		for _, uri := range []string{"file:///kept.yammm", "file:///cancelled.yammm"} {
			s.schedule(uri, func(_ context.Context, uri string) { ran = append(ran, uri) })
		}
		time.Sleep(DefaultDebounceDelay)
		synctest.Wait()
		assert.Empty(t, ran)
		s.cancelPending("file:///cancelled.yammm")
		synctest.Wait()
		for range maxConcurrentAnalysis {
			<-s.sem
		}
		synctest.Wait()
		assert.Equal(t, []string{"file:///kept.yammm"}, ran)
		assert.Empty(t, s.sem)
	})
}

// Shutdown cancels an analysis and returns once it has ended, or after three seconds.
func TestShutdown_WaitsForTheAnalysesThatRun(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ takes, waits time.Duration }{
		"one that ends":    {time.Second, time.Second},
		"one that goes on": {time.Hour, 3 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s := newTestScheduler(t)
				analyze := func(ctx context.Context) (struct{}, bool) {
					<-ctx.Done()
					time.Sleep(tt.takes)
					return struct{}{}, false
				}
				go request(context.Background(), s, requestKey{uri: scheduled}, analyze)
				s.schedule(scheduled, func(ctx context.Context, _ string) { analyze(ctx) })
				time.Sleep(DefaultDebounceDelay)
				synctest.Wait()

				start := time.Now()
				s.shutdown()
				assert.Equal(t, tt.waits, time.Since(start))
				time.Sleep(tt.takes)
			})
		})
	}
}

// A request starts a fresh analysis after every request for its key left the one that runs.
func TestRequest_TheLastRequestToLeaveCancelsTheAnalysis(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newTestScheduler(t)
		key := requestKey{uri: scheduled}
		release := make(chan struct{})
		var abandoned error
		ctx, leave := context.WithCancel(t.Context())
		go request(ctx, s, key, func(ctx context.Context) (string, bool) {
			<-release
			abandoned = ctx.Err()
			return "abandoned", true
		})
		synctest.Wait()
		leave()
		synctest.Wait()

		answered := make(chan string, 1)
		finish := make(chan struct{})
		go func() {
			answer, _ := request(t.Context(), s, key, func(context.Context) (string, bool) {
				<-finish
				return "fresh", true
			})
			answered <- answer
		}()
		synctest.Wait()
		close(release)
		synctest.Wait()
		require.ErrorIs(t, abandoned, context.Canceled)
		assert.Len(t, s.requests, 1, "the abandoned analysis removed the fresh one")
		close(finish)
		assert.Equal(t, "fresh", <-answered)
		synctest.Wait()
		assert.Empty(t, s.requests)
		assert.Empty(t, s.sem)
	})
}

func TestRequest_AnAnalysisLeftWhileItWaitsForASlotNeverStarts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newTestScheduler(t)
		for range maxConcurrentAnalysis {
			s.sem <- struct{}{}
		}
		ctx, leave := context.WithCancel(t.Context())
		started := false
		go request(ctx, s, requestKey{uri: scheduled}, func(context.Context) (struct{}, bool) {
			started = true
			return struct{}{}, true
		})
		synctest.Wait()
		leave()
		synctest.Wait()
		for range maxConcurrentAnalysis {
			<-s.sem
		}
		synctest.Wait()
		assert.False(t, started)
	})
}
