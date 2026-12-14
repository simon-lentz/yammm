// Package main provides the entry point for the yammm-lsp language server.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/simon-lentz/yammm/internal/buildversion"
	lsp "github.com/simon-lentz/yammm/internal/lsp"
)

// version is set by ldflags. [buildversion.Resolve] falls back to the build-info version for `go install
// pkg@tag` builds, which receive none.
var version = "dev"

// LevelTrace is a log level below debug.
const LevelTrace = slog.Level(-8)

// isCleanShutdown reports whether err is a normal client disconnect. It judges the error's chain and never
// its text, since a framing fault quotes the client's own header.
func isCleanShutdown(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.EPIPE)
}

func main() {
	if err := run(os.Stdout, os.Stderr, os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "yammm-lsp: %v\n", err)
		os.Exit(1)
	}
}

func run(stdout, stderr io.Writer, args []string) error {
	fs := flag.NewFlagSet("yammm-lsp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		logLevel      = fs.String("log-level", "info", "log level: error|warn|info|debug|trace")
		logFile       = fs.String("log-file", "", "log file path (empty to log to stderr)")
		moduleRoot    = fs.String("module-root", "", "override module root for import resolution (default: the nearest ancestor holding yammm.mod, else the file's directory)")
		debounceDelay = fs.Duration("debounce-delay", 0, "delay between a document change and re-analysis (0 uses the server default, 150ms)")
		showVer       = fs.Bool("version", false, "print version and exit")
		_             = fs.Bool("stdio", false, "use stdio transport (default, accepted for VS Code compatibility)")
	)

	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: yammm-lsp [options]\n\n")
		fmt.Fprintf(stderr, "YAMMM Language Server Protocol implementation.\n\n")
		fmt.Fprintf(stderr, "Options:\n")
		// The flagset discards its error messages, so the options borrow the writer.
		fs.SetOutput(stderr)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
	}

	// flag calls Usage itself on ErrHelp and on a parse failure.
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("parse flags: %w", err)
	}

	resolved := buildversion.Resolve(version)

	if *showVer {
		fmt.Fprintf(stdout, "yammm-lsp %s\n", resolved)
		return nil
	}

	logger, cleanup, err := setupLogger(*logLevel, *logFile)
	if err != nil {
		return fmt.Errorf("setup logger: %w", err)
	}
	defer cleanup()

	cfg := lsp.Config{
		ModuleRoot:    *moduleRoot,
		Version:       resolved,
		DebounceDelay: *debounceDelay,
	}
	cfg.ApplyDefaults()

	logger.Info(
		"yammm-lsp started",
		slog.String("version", cfg.Version),
		slog.Int("pid", os.Getpid()),
		slog.String("go_version", runtime.Version()),
		slog.String("os_arch", runtime.GOOS+"/"+runtime.GOARCH),
		slog.String("module_root", cfg.ModuleRoot),
		slog.String("log_level", *logLevel),
		slog.Duration("debounce_delay", cfg.DebounceDelay),
	)

	server := lsp.NewServer(logger, cfg)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	errCh := make(chan error, 1)
	go func() { errCh <- server.RunStdio() }()

	logger.Info("running on stdio")

	select {
	case err := <-errCh:
		return sessionEnd(logger, err)
	case sig := <-sigCh:
		logger.Info("received signal, shutting down", slog.String("signal", sig.String()))
		_ = server.Close() // ordered shutdown; Close always returns nil
		// RunStdio returns within its own bound once Close has ended its input.
		if err := <-errCh; err != nil {
			logger.Debug("RunStdio returned after close", slog.Any("error", err))
		}
		logger.Info("server shutdown complete")
		// LSP clients read exit code 0 as a clean shutdown.
		return nil
	}
}

// sessionEnd maps how the session ended to run's result: nil for exit code 0.
func sessionEnd(logger *slog.Logger, err error) error {
	switch {
	case err == nil:
	case errors.Is(err, lsp.ErrExitWithoutShutdown):
		logger.Warn("exit without shutdown")
		return err
	case isCleanShutdown(err):
		logger.Debug("client closed connection")
	default:
		return fmt.Errorf("run server: %w", err)
	}
	logger.Info("server shutdown complete")
	return nil
}

func setupLogger(level, logFile string) (*slog.Logger, func(), error) {
	var slogLevel slog.Level
	switch level {
	case "error":
		slogLevel = slog.LevelError
	case "warn":
		slogLevel = slog.LevelWarn
	case "info":
		slogLevel = slog.LevelInfo
	case "debug":
		slogLevel = slog.LevelDebug
	case "trace":
		slogLevel = LevelTrace
	default:
		return nil, nil, fmt.Errorf("invalid log level: %q", level)
	}

	var w io.Writer
	var cleanup func()

	if logFile != "" {
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, nil, fmt.Errorf("open log file: %w", err)
		}
		w = f
		cleanup = func() { _ = f.Close() }
	} else {
		w = os.Stderr
		cleanup = func() {}
	}

	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:     slogLevel,
		AddSource: true,
	})

	return slog.New(handler), cleanup, nil
}
