// Command mutants judges a set of mutants: for each, one change to a copy of a checkout, and whether the
// named test packages then fail.
//
// Build it once from the checkout and run the binary, so that a signal reaches the process that runs:
//
//	go build -o DIR/mutants ./internal/mutants
//	DIR/mutants <checkout> <mutants dir> <out dir> [workers, default 4]
//
// # A mutant
//
// Each <mutants dir>/<id>/ holds these regular files, read byte for byte. An entry whose name begins with "."
// is not a mutant.
//
//   - file: the path, from the checkout's root, of a regular file that git lists.
//   - search and replace: every match of search in the file becomes replace. An empty search is refused.
//   - spell: the TMPDIR spellings to run under, the words asis and folded separated by ASCII white space, at
//     least one and none twice. folded is TMPDIR's last component "T" spelled "t", the same directory only
//     on a volume that folds case.
//   - pkgs, optional: the packages to judge by, as go test takes them, separated by ASCII white space. A
//     word is neither absolute nor climbs out by "..", and matches a package of the checkout.
//
// A mutant without pkgs is judged by ./docs and by the tracked packages whose test runs compile the file
// under any configuration. A Go file is also judged by each tracked package whose go test run reads Go source
// through go/parser, and a file no build takes by every tracked package. A package that reaches a Go file
// only through a program a test builds, or that reads it as text without go/parser, is not in the set: name
// it in pkgs.
//
// A mutant directory that breaks a rule is refused by name before anything is copied, every such mutant in
// one report.
//
// # A run
//
// The checkout's unstaged tree must be clean, and the out directory empty or absent. A checkout that holds a
// submodule, a nested repository or a file the program cannot read is refused, and so is one that its
// scripts/packages.sh --check refuses. Each worker copies the files git lists in the checkout, tracked or
// untracked and not ignored, into <out dir>/work/wN, and judges its mutants there one at a time. Before each
// test run it restores what an earlier one left changed.
//
// Every go command runs under the toolchain the checkout's go.mod names, with the caller's environment and
// GOFLAGS, less GOEXPERIMENT and the variables that bind git to one repository. A run whose go env file sets
// GOEXPERIMENT is refused. The builds use a cache of the run's own.
//
// A file is judged under the first configuration in which a test binary of a named package links it: the
// plain build, -race, GOEXPERIMENT=jsonv2, -tags=mermaid, then -tags=neo4j_integration. When none links it,
// the first whose go test run builds it judges it. A file no build takes is judged under the plain build, so
// a data file that only a test behind a build tag reads is judged by tests that do not read it.
//
// After the change each test binary is held to three times its package's time before the change, and to at
// least MUTATE_FLOOR. At its limit a binary is sent SIGQUIT, so it prints its stacks, and is killed five
// seconds later. A host with no SIGQUIT kills it at the limit.
//
// A mutant left TIMEOUT runs again beside a second copy of the checkout that is never mutated, so both meet
// the host's load. One that finishes beside the copy runs again alone and takes that run's verdict.
//
// Under the plain and jsonv2 configurations a mutant the tests leave SURVIVED or NOTEST is judged again by
// its packages' benchmarks, each run once as scripts/test.sh runs them, and each binary held to
// TEST_BENCH_LIMIT.
//
// Two environment variables hold limits, each a whole number of seconds, minutes or hours up to 24 hours:
//
//	MUTATE_FLOOR (default 60s; the least limit of a test binary)
//	TEST_BENCH_LIMIT (default 2m; the limit of a benchmark binary)
//
// # Verdicts
//
// The words, in the order they are decided. Any step after NOFOLD can reach ERROR.
//
//   - NOFOLD: the spelling is folded and the host has none. No log is written.
//   - NOMATCH: the search is not in the file, or the replacement leaves the file as it was.
//   - NOTCOMPILED: no build of the named packages' test run compiles the file on this host, under any
//     configuration, and the file is not data a test could read.
//   - RED: the named packages' tests, or the benchmarks that judge the mutant, do not pass before the
//     change.
//   - NOBUILD: a package or a test binary of the changed tree does not build, or the binary cannot start.
//   - KILLED: a named package's test binary failed by itself, or exited 0 and left a result the gate's
//     summary fails, or the benchmark run failed.
//   - TIMEOUT: the program stopped a binary at its limit, and the unmutated copy beside it passed. The
//     mutant hangs a test.
//   - LOADED: the unmutated copy was also stopped, so the host's load decided. Run the mutant again when the
//     host is quiet.
//   - SURVIVED: every named package passed or has no test files, and at least one reported a test start.
//   - NOTEST: as SURVIVED, and no package reported a test start.
//   - ERROR: the run could not judge the mutant, and its log says why. An outcome the program cannot account
//     for is ERROR, never another verdict.
//
// A line a test binary prints can decide the verdict of a zero exit, for this program as for the gate, and a
// printed test start can move a mutant from NOTEST to SURVIVED.
//
// # What a run leaves
//
// <out dir>/results.tsv holds one row for each mutant and spelling, written by encoding/csv with a tab
// between cells, under the header id, spelling, verdict, seconds, worker, failing tests, packages,
// configuration. The failing tests are those go test reported failed in a package that failed, and those
// still open in a binary that exited 0 or was stopped. <out dir>/logs/<id>.<spelling>.log holds what each
// package that did not pass printed.
//
// work/worker.N.out and work/results.wN.tsv are each worker's own record, and all that a run stopped by a
// signal leaves beside the logs. The worker trees, the runners' records and the build cache are removed at
// exit. Each one the run cannot remove is named, and a run that would exit 0 then exits 1.
//
// On unix INT, TERM, HUP and QUIT each stop the run, and on another host an interrupt does. The exit status
// is 0 when no row is ERROR or LOADED and the run completes, 1 when a row is or the run itself fails, 2 for a
// refusal, and 128 plus the signal's number for a run a signal stopped.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const superviseFlag = "-supervise"

func main() {
	os.Exit(mainStatus(nil))
}

// mainStatus runs what the arguments ask for, a run over a set or go test's -exec runner, and returns its
// exit status.
func mainStatus(seed fs.FS) int {
	if len(os.Args) > 1 && os.Args[1] == superviseFlag {
		return supervise(os.Args[2:], os.Environ(), os.Stderr)
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "mutants: %v\n", err)
		return 2
	}
	ctx, stopped := notifyContext(context.Background())
	code := judgeSet(ctx, os.Args[1:], os.Environ(), self, seed, os.Stdout, os.Stderr)
	if sig := stopped(); sig != 0 {
		return 128 + sig
	}
	return code
}

// notifyContext returns a context the first stop signal cancels, and a function that returns that signal's
// number, or 0. A later signal is taken and changes nothing, so it cannot cut the stop short.
func notifyContext(parent context.Context) (ctx context.Context, stopped func() int) {
	ctx, cancel := context.WithCancel(parent)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, stopSignals()...)
	var mu sync.Mutex
	number := 0
	go func() {
		for sig := range signals {
			mu.Lock()
			if number == 0 {
				number = signalNumber(sig)
				cancel()
			}
			mu.Unlock()
		}
	}()
	return ctx, func() int {
		mu.Lock()
		defer mu.Unlock()
		return number
	}
}

// refusal is an error for which the run exits 2: nothing was copied or judged.
type refusal struct{ message string }

func (r refusal) Error() string { return r.message }

func refusef(format string, args ...any) error {
	return refusal{fmt.Sprintf(format, args...)}
}

// judgeSet judges the mutants args name and returns the exit status. self is the program go test starts as
// its -exec runner, and seed the files the build cache starts with, or nil.
func judgeSet(ctx context.Context, args, environ []string, self string, seed fs.FS, stdout, stderr io.Writer) int {
	r, err := newRun(ctx, args, environ, self)
	if err != nil {
		fmt.Fprintf(stderr, "mutants: %v\n", err)
		if _, ok := err.(refusal); ok { //nolint:errorlint // newRun returns a refusal unwrapped
			return 2
		}
		return 1
	}
	status := 1
	if err := copySeed(r.cache, seed); err != nil {
		fmt.Fprintf(stderr, "mutants: %v\n", err)
	} else {
		status = r.judge(ctx, stdout, stderr)
	}
	if !r.removeWork(stderr) && status == 0 {
		return 1
	}
	return status
}

// A run is one invocation of the program over a set.
type run struct {
	checkout string
	out      string
	work     string // out/work: the worker trees, the build cache, the runners' records and each worker's record
	cache    string
	mutants  []mutant
	workers  int
	floor    time.Duration // the least limit of one test binary
	bench    time.Duration // the limit of one benchmark binary
	asis     string        // TMPDIR as the host resolves it, with a trailing separator
	folded   string        // the folded spelling, empty on a host without one
	env      []string
	exec     string // go test's -exec value: this program as the runner
	tracked  []string
	others   []string // untracked files git does not ignore
}

func newRun(ctx context.Context, args, environ []string, self string) (*run, error) {
	if len(args) < 3 || len(args) > 4 {
		return nil, refusef("usage: mutants <checkout> <mutants dir> <out dir> [workers]")
	}
	r := &run{workers: 4}
	if len(args) == 4 {
		n, err := strconv.Atoi(args[3])
		if err != nil || n < 1 || strconv.Itoa(n) != args[3] {
			return nil, refusef("workers must be a positive integer, got %q", args[3])
		}
		r.workers = n
	}
	var err error
	if r.floor, err = parseLimit(floorVar, envValue(environ, floorVar), limitFloor); err != nil {
		return nil, err
	}
	if r.bench, err = parseLimit(benchLimitVar, envValue(environ, benchLimitVar), benchLimit); err != nil {
		return nil, err
	}
	if r.exec, err = execValue(self); err != nil {
		return nil, err
	}
	if r.checkout, err = realDir(args[0]); err != nil {
		return nil, refusef("the checkout: %v", err)
	}
	mutantsDir, err := realDir(args[1])
	if err != nil {
		return nil, refusef("the mutants directory: %v", err)
	}
	if r.env, err = cleanEnv(ctx, environ); err != nil {
		return nil, err
	}
	if err := r.prepareOut(args[2]); err != nil {
		return nil, err
	}
	if err := r.listFiles(ctx); err != nil {
		return nil, err
	}
	if r.env, err = pinToolchain(ctx, r.checkout, r.env); err != nil {
		return nil, err
	}
	if err := checkExperiments(ctx, r.checkout, r.env); err != nil {
		return nil, err
	}
	if err := r.refuseUntrackedGo(ctx); err != nil {
		return nil, err
	}
	r.asis, r.folded, err = tmpSpellings(envValue(r.env, "TMPDIR"))
	if err != nil {
		return nil, err
	}
	if r.mutants, err = readMutants(ctx, r, mutantsDir); err != nil {
		return nil, err
	}
	for _, dir := range []string{r.work, filepath.Join(r.out, "logs")} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("the out directory: %w", err)
		}
	}
	r.cache = filepath.Join(r.work, "gocache")
	r.env = setEnv(r.env, "GOCACHE", r.cache)
	return r, nil
}

// scripts/test.sh reads benchLimitVar too.
const (
	floorVar      = "MUTATE_FLOOR"
	benchLimitVar = "TEST_BENCH_LIMIT"
)

const (
	limitFactor = 3
	limitFloor  = time.Minute
)

// parseLimit reads the limit variable name holds, unset when it is empty: digits with no leading zero, then
// s, m or h, from one second up to 24 hours.
func parseLimit(name, value string, unset time.Duration) (time.Duration, error) {
	if value == "" {
		return unset, nil
	}
	units := map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour}
	unit, ok := units[value[len(value)-1]]
	n, err := strconv.Atoi(value[:len(value)-1])
	if !ok || err != nil || n < 1 || strconv.Itoa(n) != value[:len(value)-1] || time.Duration(n) > 24*time.Hour/unit {
		return 0, refusef("%s must be a whole number of seconds, minutes or hours from 1 up to 24 hours, with no leading zero, such as 900s or 15m, got %q", name, value)
	}
	return time.Duration(n) * unit, nil
}

// execValue spells self as go test's -exec flag reads it: fields split at white space, and a field that opens
// on a quote kept whole to the same quote.
func execValue(self string) (string, error) {
	for _, quote := range []string{"", "'", `"`} {
		if quote == "" && !strings.ContainsAny(self, " \t\n\r") && !strings.HasPrefix(self, "'") && !strings.HasPrefix(self, `"`) ||
			quote != "" && !strings.Contains(self, quote) {
			return quote + self + quote + " " + superviseFlag, nil
		}
	}
	return "", refusef("this program's path %q holds white space and both quote characters, so go test cannot be given it as its -exec runner", self)
}

func realDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("%s: %w", dir, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("%s: %w", dir, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("%s: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	return resolved, nil
}

// prepareOut resolves the out directory and refuses one the run cannot own. A used directory would keep an
// earlier run's rows and logs beside this run's.
func (r *run) prepareOut(out string) error {
	// The go command writes a path into files it reads back as text, and cannot open one that is not.
	if !utf8.ValidString(out) {
		return refusef("the out directory %q is not named in UTF-8, and the go command cannot work under such a path", out)
	}
	if err := os.MkdirAll(out, 0o750); err != nil {
		return refusef("the out directory: %v", err)
	}
	var err error
	if r.out, err = realDir(out); err != nil {
		return refusef("the out directory: %v", err)
	}
	entries, err := os.ReadDir(r.out)
	if err != nil {
		return refusef("the out directory: %v", err)
	}
	if len(entries) > 0 {
		return refusef("the out directory %s is not empty: a run takes a directory no run has used", r.out)
	}
	r.work = filepath.Join(r.out, "work")
	return nil
}

// within reports whether dir is root or under it. It compares directories by identity, since a case-folding
// volume accepts other spellings.
func within(root, dir string) (bool, error) {
	rootInfo, err := os.Stat(root)
	if err != nil {
		return false, fmt.Errorf("%s: %w", root, err)
	}
	for at := dir; ; at = filepath.Dir(at) {
		info, err := os.Stat(at)
		if err != nil {
			return false, fmt.Errorf("%s: %w", at, err)
		}
		if os.SameFile(rootInfo, info) {
			return true, nil
		}
		if filepath.Dir(at) == at {
			return false, nil
		}
	}
}

// tmpSpellings returns the two spellings of the directory tmp names, each with a trailing separator. folded
// is empty unless the last component is "T" and its sibling "t" is the same directory.
func tmpSpellings(tmp string) (asis, folded string, err error) {
	if tmp == "" {
		tmp = os.TempDir()
	}
	resolved, err := realDir(tmp)
	if err != nil {
		return "", "", refusef("TMPDIR: %v", err)
	}
	asis = resolved + string(filepath.Separator)
	if filepath.Base(resolved) != "T" {
		return asis, "", nil
	}
	candidate := filepath.Join(filepath.Dir(resolved), "t")
	realInfo, err := os.Stat(resolved)
	if err != nil {
		return "", "", refusef("TMPDIR: %v", err)
	}
	if info, err := os.Stat(candidate); err == nil && os.SameFile(realInfo, info) {
		folded = candidate + string(filepath.Separator)
	}
	return asis, folded, nil
}

func copySeed(cache string, seed fs.FS) error {
	if seed == nil {
		return nil
	}
	if err := os.CopyFS(cache, seed); err != nil {
		return fmt.Errorf("the build cache seed: %w", err)
	}
	return nil
}

// refuseUntrackedGo refuses the checkout scripts/packages.sh --check refuses. A checkout without the script
// is not checked.
func (r *run) refuseUntrackedGo(ctx context.Context) error {
	script := filepath.Join(r.checkout, "scripts", "packages.sh")
	if _, err := os.Lstat(script); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	cmd := exec.CommandContext(ctx, "bash", script, "--check")
	cmd.Dir = r.checkout
	cmd.Env = r.env
	if out, err := cmd.CombinedOutput(); err != nil {
		return refusef("scripts/packages.sh --check refuses the checkout, as each gate script that takes its package list would (%v):\n%s", err, bytes.TrimSpace(out))
	}
	return nil
}

// removeWork removes what only a running run needs: the worker trees, the build cache and the runners'
// records. It names each directory it cannot remove, and reports whether it removed all.
func (r *run) removeWork(stderr io.Writer) (removed bool) {
	entries, err := os.ReadDir(r.work)
	if err != nil {
		fmt.Fprintf(stderr, "mutants: %v\n", err)
		return false
	}
	removed = true
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := removeAll(filepath.Join(r.work, e.Name())); err != nil {
			fmt.Fprintf(stderr, "mutants: %v, which the run leaves behind\n", err)
			removed = false
		}
	}
	return removed
}

// removeAll removes a tree that may hold directories without write permission, as a module cache does.
func removeAll(dir string) error {
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil //nolint:nilerr // what cannot be walked is left for RemoveAll to report
		}
		return os.Chmod(path, 0o700) //nolint:gosec // a directory of the run's own, about to be removed
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", dir, err)
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove %s: %w", dir, err)
	}
	return nil
}
