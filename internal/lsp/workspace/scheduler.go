package workspace

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
)

// DefaultDebounceDelay is the delay from a change to its analysis when [Config.DebounceDelay] is not
// positive.
const DefaultDebounceDelay = 150 * time.Millisecond

// maxConcurrentAnalysis bounds the analyses that run at once. One edit of a widely imported schema schedules
// one for each importer.
const maxConcurrentAnalysis = 4

// debounceEntry is one document's pending analysis. A callback compares pointers to remove its own entry
// alone, since a newer one may have replaced it.
type debounceEntry struct {
	timer  *time.Timer
	cancel context.CancelFunc
}

// analysisScheduler runs debounced analyses and request analyses. debounceMu guards debounces, and must never be
// acquired while Workspace.mu is held.
type analysisScheduler struct {
	debounceMu sync.Mutex
	debounces  map[string]*debounceEntry

	// bgCtx is cancelled at shutdown.
	bgCtx    context.Context //nolint:containedctx // workspace-lifetime context, not request-scoped
	bgCancel context.CancelFunc

	analyzer *analysis.Analyzer

	logger *slog.Logger

	debounceDelay time.Duration

	sem chan struct{}

	wg sync.WaitGroup

	// stoppingMu makes goAttach's check of stopping and its start of a goroutine one step to shutdown.
	stoppingMu sync.RWMutex
	stopping   bool

	requestsMu sync.Mutex
	requests   map[requestKey]*requestRun
}

// requestKey names one request analysis: of a yammm document after change seq, or of a markdown document at
// version.
type requestKey struct {
	uri      string
	markdown bool
	seq      uint64
	version  int
}

// requestRun is a request analysis that every request for its key shares. result is set before done is
// closed, and is nil when the analysis reports false.
type requestRun struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	result  any
}

func newAnalysisScheduler(logger *slog.Logger, bgCtx context.Context, bgCancel context.CancelFunc, debounceDelay time.Duration) *analysisScheduler {
	if debounceDelay <= 0 {
		debounceDelay = DefaultDebounceDelay
	}
	s := &analysisScheduler{
		debounces:     make(map[string]*debounceEntry),
		requests:      make(map[requestKey]*requestRun),
		bgCtx:         bgCtx,
		bgCancel:      bgCancel,
		analyzer:      analysis.NewAnalyzer(logger),
		logger:        logger,
		debounceDelay: debounceDelay,
		sem:           make(chan struct{}, maxConcurrentAnalysis),
	}
	return s
}

// goAttach runs f in a goroutine that shutdown waits for, or returns false once shutdown has begun.
func (s *analysisScheduler) goAttach(f func()) bool {
	s.stoppingMu.RLock()
	if s.stopping {
		s.stoppingMu.RUnlock()
		return false
	}
	s.wg.Go(f)
	s.stoppingMu.RUnlock()
	return true
}

// schedule runs analyzeFn for uri after the debounce delay, in place of any analysis pending or running for
// uri.
func (s *analysisScheduler) schedule(uri string, analyzeFn func(context.Context, string)) {
	s.debounceMu.Lock()
	defer s.debounceMu.Unlock()

	if existing, ok := s.debounces[uri]; ok {
		existing.timer.Stop()
		existing.cancel()
	}

	analyzeCtx, cancel := context.WithCancel(s.bgCtx)

	entry := &debounceEntry{cancel: cancel}

	delay := s.debounceDelay
	if delay == 0 {
		delay = DefaultDebounceDelay
	}

	// The slot is taken inside the goroutine, so a goroutine that waits for one still ends on cancellation.
	entry.timer = time.AfterFunc(delay, func() {
		select {
		case <-analyzeCtx.Done():
			return
		default:
		}

		if !s.goAttach(func() {
			select {
			case s.sem <- struct{}{}:
			case <-analyzeCtx.Done():
				return
			}
			defer func() { <-s.sem }()

			analyzeFn(analyzeCtx, uri)

			s.debounceMu.Lock()
			if s.debounces[uri] == entry {
				delete(s.debounces, uri)
			}
			s.debounceMu.Unlock()
		}) {
			cancel()
		}
	})

	s.debounces[uri] = entry
}

// request returns analyzeFn's result for key, run once in a slot for the requests that ask while it runs, and
// cancelled by shutdown or by the last of them to leave, never by a change. It reports false when ctx ends
// first, analyzeFn does, or the scheduler has shut down.
func request[T any](ctx context.Context, s *analysisScheduler, key requestKey, analyzeFn func(context.Context) (T, bool)) (T, bool) { //nolint:contextcheck // a run outlives the request that starts it
	var zero T
	s.requestsMu.Lock()
	run, ok := s.requests[key]
	if !ok {
		runCtx, cancel := context.WithCancel(s.bgCtx)
		run = &requestRun{done: make(chan struct{}), cancel: cancel}
		if !s.goAttach(func() {
			defer close(run.done)
			defer cancel()
			select {
			case s.sem <- struct{}{}:
				if result, ok := analyzeFn(runCtx); ok {
					run.result = result
				}
				<-s.sem
			case <-runCtx.Done():
			}
			s.requestsMu.Lock()
			s.forgetLocked(key, run)
			s.requestsMu.Unlock()
		}) {
			s.requestsMu.Unlock()
			cancel()
			return zero, false
		}
		s.requests[key] = run
	}
	run.waiters++
	s.requestsMu.Unlock()

	select {
	case <-run.done:
		result, ok := run.result.(T)
		return result, ok
	case <-ctx.Done():
		s.requestsMu.Lock()
		if run.waiters--; run.waiters == 0 {
			run.cancel()
			s.forgetLocked(key, run)
		}
		s.requestsMu.Unlock()
		return zero, false
	}
}

// forgetLocked removes run from the requests, unless a later run for key has replaced it.
func (s *analysisScheduler) forgetLocked(key requestKey, run *requestRun) {
	if s.requests[key] == run {
		delete(s.requests, key)
	}
}

// cancelPending cancels the analysis pending or running for uri.
func (s *analysisScheduler) cancelPending(uri string) {
	s.debounceMu.Lock()
	defer s.debounceMu.Unlock()

	if entry, ok := s.debounces[uri]; ok {
		entry.timer.Stop()
		entry.cancel()
		delete(s.debounces, uri)
	}
}

// shutdown refuses new analyses, cancels the pending and running ones, and waits at most three seconds for
// those that run.
func (s *analysisScheduler) shutdown() {
	s.stoppingMu.Lock()
	s.stopping = true
	s.stoppingMu.Unlock()

	s.bgCancel()

	s.debounceMu.Lock()
	for uri, entry := range s.debounces {
		entry.timer.Stop()
		entry.cancel()
		delete(s.debounces, uri)
	}
	s.debounceMu.Unlock()

	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		if s.logger != nil {
			s.logger.Warn("analysis goroutines did not exit within shutdown timeout")
		}
	}
}

func (s *analysisScheduler) backgroundContext() context.Context {
	return s.bgCtx
}
