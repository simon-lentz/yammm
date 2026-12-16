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

// analysisScheduler runs debounced analyses. debounceMu guards debounces, and must never be acquired while
// Workspace.mu is held.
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
}

func newAnalysisScheduler(logger *slog.Logger, bgCtx context.Context, bgCancel context.CancelFunc, debounceDelay time.Duration) *analysisScheduler {
	if debounceDelay <= 0 {
		debounceDelay = DefaultDebounceDelay
	}
	s := &analysisScheduler{
		debounces:     make(map[string]*debounceEntry),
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

// flush starts the analysis pending for uri now, in place of at the end of its delay.
func (s *analysisScheduler) flush(uri string) {
	s.debounceMu.Lock()
	defer s.debounceMu.Unlock()
	if entry, ok := s.debounces[uri]; ok && entry.timer.Stop() {
		entry.timer.Reset(0)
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
