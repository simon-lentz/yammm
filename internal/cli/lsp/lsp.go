// Package lsp is the yammm lsp command, which serves [lsp.Server] over stdin and stdout.
package lsp

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/lsp"
)

// levelTrace is a log level below debug.
const levelTrace = slog.Level(-8)

var logLevels = []cli.Choice[slog.Level]{
	{Name: "error", Value: slog.LevelError},
	{Name: "warn", Value: slog.LevelWarn},
	{Name: "info", Value: slog.LevelInfo},
	{Name: "debug", Value: slog.LevelDebug},
	{Name: "trace", Value: levelTrace},
}

// New returns the command, which reports version to its client.
func New(version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lsp",
		Short: "Run the language server for an editor",
		Long: `Serve the Language Server Protocol over stdin and stdout.

The log is JSON lines, on stderr unless --log-file names a file. The command
takes no --json.

Exit code 0 when the session ends by shutdown and exit, by the client closing
the connection, or by SIGINT or SIGTERM. Exit code 1 when the client sends exit
before shutdown. Exit code 2 for a usage error. Exit code 3 for any other
failure, an input that ends inside a message included.`,
		Version: version,
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return run(cmd, version) },
	}
	cmd.Flags().String("log-level", "info", "log level: error, warn, info, debug or trace")
	cli.RegisterChoices(cmd, "log-level", logLevels)
	cmd.Flags().String("log-file", "", "append the log to this file instead of stderr")
	cmd.Flags().String("module-root", "", "root directory for module-style imports (default: the nearest ancestor holding yammm.mod, else the file's directory)")
	cmd.Flags().Duration("debounce-delay", 0, "delay between a document change and its analysis (0 means 150ms)")
	cmd.Flags().Bool("stdio", false, "serve over stdio, the one transport; editors pass it")
	// Defined here so cobra's version flag takes no -v shorthand.
	cmd.Flags().Bool("version", false, "print the version")
	cmd.SetVersionTemplate("yammm version {{.Version}}\n")
	return cmd
}

func run(cmd *cobra.Command, version string) error {
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return cli.Usagef("%q takes no --json: its log is JSON lines, not one document", cmd.CommandPath())
	}
	level, _ := cmd.Flags().GetString("log-level")
	file, _ := cmd.Flags().GetString("log-file")
	logger, closeLog, err := openLog(cmd.ErrOrStderr(), level, file)
	if err != nil {
		return err
	}
	defer closeLog()

	root, _ := cmd.Flags().GetString("module-root")
	delay, _ := cmd.Flags().GetDuration("debounce-delay")
	cfg := lsp.Config{ModuleRoot: root, Version: version, DebounceDelay: delay}
	cfg.ApplyDefaults()
	logger.Info(
		"yammm lsp started",
		slog.String("version", cfg.Version),
		slog.Int("pid", os.Getpid()),
		slog.String("go_version", runtime.Version()),
		slog.String("os_arch", runtime.GOOS+"/"+runtime.GOARCH),
		slog.String("module_root", cfg.ModuleRoot),
		slog.String("log_level", level),
		slog.Duration("debounce_delay", cfg.DebounceDelay),
	)
	return serve(logger, lsp.NewServer(logger, cfg))
}

// serve runs server until its session ends or a signal stops it.
func serve(logger *slog.Logger, server *lsp.Server) error {
	// By default a write to a client that left ends the process. The server reads the failed write as a disconnect.
	signal.Ignore(syscall.SIGPIPE)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)

	ended := make(chan error, 1)
	go func() { ended <- server.RunStdio() }()

	select {
	case err := <-ended:
		return sessionEnd(logger, err)
	case sig := <-signals:
		logger.Info("received signal, shutting down", slog.String("signal", sig.String()))
		_ = server.Close() // Close always returns nil
		// RunStdio returns within its own bound once Close has ended its input.
		if err := <-ended; err != nil {
			logger.Debug("RunStdio returned after close", slog.Any("error", err))
		}
		logger.Info("server shutdown complete")
		return nil
	}
}

// sessionEnd returns the failure that err, the end of a session, earns, and nil for a clean end.
func sessionEnd(logger *slog.Logger, err error) error {
	switch {
	case err == nil:
	case errors.Is(err, lsp.ErrExitWithoutShutdown):
		logger.Warn("exit without shutdown")
		// The protocol gives this end exit code 1.
		return cli.Validationf("%w", err)
	case isDisconnect(err):
		logger.Debug("client closed connection")
	default:
		return cli.Runtimef("run server: %w", err)
	}
	logger.Info("server shutdown complete")
	return nil
}

// isDisconnect reports whether err is a client that closed the connection. It judges the error's chain and
// never its text, since a framing fault quotes the client's own header.
func isDisconnect(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed)
}

// openLog returns a logger that writes to file, or to stderr when file is empty, and a function that closes
// the file.
func openLog(stderr io.Writer, level, file string) (*slog.Logger, func(), error) {
	threshold, err := cli.Choose("log-level", level, logLevels)
	if err != nil {
		return nil, nil, err
	}
	w, closeLog := stderr, func() {}
	if file != "" {
		f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, nil, cli.Runtimef("open log file: %w", err)
		}
		w, closeLog = f, func() { _ = f.Close() }
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: threshold, AddSource: true})), closeLog, nil
}
