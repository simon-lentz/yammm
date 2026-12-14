package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/simon-lentz/yammm/internal/testjson"
)

// A configuration is one way a gate builds the module.
type configuration struct {
	name    string
	flags   []string      // build flags, for go list, go build and go test
	env     []string      // name=value
	timeout time.Duration // the -timeout the gate job that makes it gives the go test that runs its tests
	bench   bool          // the gate also runs each benchmark of this build once
}

// benchLimit is how long scripts/test.sh lets a benchmark binary run when TEST_BENCH_LIMIT is unset.
const benchLimit = 2 * time.Minute

// configurations are the test builds a gate makes on one host, in the order a file is tried under them.
// scripts/test.sh runs the benchmarks of the plain and jsonv2 builds.
func configurations() []configuration {
	return []configuration{
		{name: "default", timeout: 10 * time.Minute, bench: true},
		{name: "race", flags: []string{"-race"}, env: []string{"CGO_ENABLED=1"}, timeout: 10 * time.Minute},
		{name: "jsonv2", env: []string{"GOEXPERIMENT=jsonv2"}, timeout: 10 * time.Minute, bench: true},
		{name: "mermaid", flags: []string{"-tags=mermaid"}, timeout: 5 * time.Minute},
		{name: "neo4j_integration", flags: []string{"-tags=neo4j_integration"}, timeout: 20 * time.Minute},
	}
}

func (c configuration) environment(env []string) []string {
	for _, kv := range c.env {
		name, value, _ := strings.Cut(kv, "=")
		env = setEnv(env, name, value)
	}
	return env
}

const (
	verdictKilled      = "KILLED"
	verdictSurvived    = "SURVIVED"
	verdictTimeout     = "TIMEOUT"
	verdictLoaded      = "LOADED"
	verdictNoBuild     = "NOBUILD"
	verdictRed         = "RED"
	verdictNoMatch     = "NOMATCH"
	verdictNoFold      = "NOFOLD"
	verdictNoTest      = "NOTEST"
	verdictNotCompiled = "NOTCOMPILED"
	verdictError       = "ERROR"
)

// What one named package did in a test run.
const (
	packagePassed     = "passed"
	packageNoTests    = "passed and ran no test"
	packageNoFiles    = "has no test files"
	packageFailed     = "failed"
	packageExited     = "failed though its binary exited 0"
	packageTimedOut   = "was stopped at the limit"
	packageOutputOpen = "left its output open after it exited"
	packageNotBuilt   = "was not built"
	packageNotStarted = "did not start"
)

type testRun struct {
	tally    testjson.Tally
	packages []listed             // the named packages, in import-path order
	state    map[string]string    // import path to what the package did
	output   map[string][]printed // import path to what its binary and the go command printed for it
	plain    []string             // what the go command printed outside any package
	exit     int
	fault    string // why the run cannot be read; empty when it can
	// By import path: each started binary's run time, each package's limit, and each package's time before
	// the change.
	elapsed, limits, before map[string]time.Duration
}

// printed is the text of one output event and the test go test gave it to.
type printed struct{ test, text string }

// test runs go test over patterns in at under config, with tmp as TMPDIR, and classifies every named package.
// before holds each package's time in the run before the change, and is nil for that run itself.
func (w *worker) test(ctx context.Context, at *tree, config configuration, tmp string, patterns []string, bench bool, before map[string]time.Duration) (*testRun, error) {
	r := w.tree.run
	env := setEnv(config.environment(r.env), "TMPDIR", tmp)
	named, err := goList(ctx, at.dir, env, slices.Concat(config.flags, []string{"--"}, patterns)...)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(named, func(a, b listed) int { return strings.Compare(a.ImportPath, b.ImportPath) })
	records := filepath.Join(r.work, "records."+filepath.Base(at.dir))
	if err := removeAll(records); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(records, 0o750); err != nil {
		return nil, fmt.Errorf("the runners' records: %w", err)
	}
	run := &testRun{packages: named, state: map[string]string{}, output: map[string][]printed{}, limits: map[string]time.Duration{}, elapsed: map[string]time.Duration{}}
	if !bench && before != nil {
		run.before = before
		byDir := map[string]time.Duration{}
		for _, pkg := range named {
			if took, ok := before[pkg.ImportPath]; ok {
				run.limits[pkg.ImportPath] = max(r.floor, limitFactor*took)
				byDir[pkg.Dir] = run.limits[pkg.ImportPath]
			}
		}
		if err := writeLimits(filepath.Join(records, limitsName), byDir); err != nil {
			return nil, err
		}
	}
	timeout := testTimeout(config, r.floor, run.limits)
	args := []string{"test", "-json", "-count=1", "-failfast=false", "-p=2", "-timeout=" + timeout.String()}
	limit := backstop(timeout)
	switch {
	case bench:
		// Under -bench go test bounds neither a binary nor its wait for the binary's output: the runner sets
		// both.
		limit = r.bench
		args = []string{"test", "-json", "-count=1", "-p=2", "-run=^$", "-bench=.", "-benchtime=1x", "-timeout=" + benchLimit.String()}
	case before != nil:
		limit = r.floor
	}
	for _, pkg := range named {
		if _, ok := run.limits[pkg.ImportPath]; !ok {
			run.limits[pkg.ImportPath] = limit
		}
	}
	args = slices.Concat(args, []string{"-exec=" + r.exec}, config.flags, patterns)
	env = setEnv(setEnv(env, recordVar, records), superviseLimitVar, limit.String())
	var stdout, stderr bytes.Buffer
	if run.exit, err = goCommand(ctx, at.dir, env, &stdout, &stderr, args...); err != nil {
		return nil, err
	}
	err = testjson.Read(&stdout, func(e testjson.Event) {
		run.tally.Add(e)
		switch e.Action {
		case "output":
			run.output[e.Package] = append(run.output[e.Package], printed{e.Test, e.Output})
		case "build-output":
			run.plain = append(run.plain, e.Output)
		}
	}, func(line string) { run.plain = append(run.plain, line+"\n") })
	if err != nil {
		return nil, fmt.Errorf("go test: %w", err)
	}
	run.plain = append(run.plain, stderr.String())
	seen, err := readRecords(records)
	if err != nil {
		return nil, err
	}
	run.classify(seen)
	for _, pkg := range named {
		if rec, ok := seen[pkg.Dir]; ok && rec.StartError == "" {
			run.elapsed[pkg.ImportPath] = rec.Elapsed
		}
	}
	return run, nil
}

// testTimeout returns the gate job's -timeout, or a minute past the floor or the longest of limits when that
// is longer. So no binary's own alarm fires before the runner's limit.
func testTimeout(config configuration, floor time.Duration, limits map[string]time.Duration) time.Duration {
	timeout := max(config.timeout, floor+time.Minute)
	for _, limit := range limits {
		timeout = max(timeout, limit+time.Minute)
	}
	return timeout
}

// backstop returns the runner's limit for a binary go test holds to timeout. It falls after the binary's own
// alarm and before go test kills the runner, so the runner writes its record.
func backstop(timeout time.Duration) time.Duration {
	return timeout + time.Minute/2
}

// classify says what each named package did, from the go command's result, the runner's record and the test
// starts. The first package that none of them accounts for is the run's fault.
func (t *testRun) classify(records map[string]record) {
	failures, refused := 0, 0
	for _, pkg := range t.packages {
		rec, ran := records[pkg.Dir]
		started := ran && rec.StartError == ""
		result := t.tally.Result(pkg.ImportPath)
		state := ""
		switch {
		// A binary stopped at the limit can still exit 0, as one whose test catches SIGQUIT does, and then
		// print any result line.
		case started && rec.TimedOut:
			state = packageTimedOut
		case started && rec.Ended != "":
			if t.fault == "" {
				t.fault = fmt.Sprintf("%s's test binary was ended by no exit and no stop of the runner's: %s", pkg.ImportPath, rec.Ended)
			}
		// Only a benchmark run's runner holds the output, and fails the binary.
		case started && rec.OutputOpen:
			state = packageOutputOpen
		// A binary that exited 0 with a test open gets no package result of the go command's, and one that
		// left its output open gets its fail. The gate's summary fails both.
		case started && rec.Exit == 0 && (result == "" || result == "fail"):
			state = packageExited
		case result == "skip" && !ran:
			state = packageNoFiles
		// Under -cover go test passes a package with no test files and with statements, and starts no binary.
		case result == "pass" && !ran && len(pkg.TestGoFiles)+len(pkg.XTestGoFiles) == 0:
			state = packageNoFiles
		case result == "fail" && !ran && t.tally.FailedBuild(pkg.ImportPath) != "":
			state = packageNotBuilt
		case result == "fail" && ran && rec.StartError != "":
			state = packageNotStarted
		case result == "fail" && rec.Exit != 0:
			state = packageFailed
		// A skip for a binary that ran is a line it printed; the gate passes it.
		case (result == "pass" || result == "skip") && started && rec.Exit == 0 && t.tally.Started(pkg.ImportPath) > 0:
			state = packagePassed
		case (result == "pass" || result == "skip") && started && rec.Exit == 0:
			state = packageNoTests
		default:
			if t.fault == "" {
				t.fault = fmt.Sprintf("%s reported %q, and its test binary's record is %+v (present: %t)", pkg.ImportPath, result, rec, ran)
			}
		}
		t.state[pkg.ImportPath] = state
		// go test fails every package that reports no pass or skip, and can pass one whose binary ran and
		// exited 0.
		if result != "pass" && result != "skip" {
			refused++
			if !started || rec.Exit != 0 {
				failures++
			}
		}
	}
	// The runner's limits file can be lost, and the runner then held the binary to another limit.
	for _, pkg := range t.packages {
		rec, ran := records[pkg.Dir]
		if want, set := t.limits[pkg.ImportPath]; ran && set && t.fault == "" && rec.Limit != want {
			t.fault = fmt.Sprintf("%s's runner held its binary to %v, not to its limit of %v", pkg.ImportPath, rec.Limit, want)
		}
	}
	switch {
	case len(t.packages) == 0:
		t.fault = "the run named no package"
	case t.fault == "" && failures > 0 && t.exit == 0:
		t.fault = fmt.Sprintf("go test exited 0 and %d of its packages failed", failures)
	case t.fault == "" && refused == 0 && t.exit != 0:
		t.fault = fmt.Sprintf("go test exited %d and every package reported a pass or skip", t.exit)
	}
}

func (t *testRun) count(states ...string) int {
	n := 0
	for _, pkg := range t.packages {
		if slices.Contains(states, t.state[pkg.ImportPath]) {
			n++
		}
	}
	return n
}

func (t *testRun) green() bool {
	return t.fault == "" && t.count(packagePassed, packageNoTests, packageNoFiles) == len(t.packages)
}

func (t *testRun) verdict() string {
	switch {
	case t.fault != "":
		return verdictError
	case t.count(packageNotBuilt, packageNotStarted) > 0:
		return verdictNoBuild
	case t.count(packageFailed, packageExited, packageOutputOpen) > 0:
		return verdictKilled
	case t.count(packageTimedOut) > 0:
		return verdictTimeout
	case t.count(packagePassed) > 0:
		return verdictSurvived
	default:
		return verdictNoTest
	}
}

// tests returns, sorted and once each, the tests reported with result in the packages in state. A test binary
// can print such a report for any name, so no verdict rests on them.
func (t *testRun) tests(state, result string) []string {
	var names []string
	for _, pkg := range t.packages {
		if t.state[pkg.ImportPath] == state {
			names = append(names, t.tally.Tests(pkg.ImportPath, result)...)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// failing returns, sorted and once each, the tests of a failed package that failed, and those of a package
// whose binary exited 0 that failed or were still open.
func (t *testRun) failing() []string {
	names := slices.Concat(t.tests(packageFailed, "fail"), t.tests(packageExited, "fail"), t.unfinished(packageExited), t.tests(packageOutputOpen, "fail"))
	slices.Sort(names)
	return slices.Compact(names)
}

// own returns, for each test of pkg, the output events go test gave it.
func (t *testRun) own(pkg string) map[string][]string {
	own := map[string][]string{}
	for _, l := range t.output[pkg] {
		own[l.test] = append(own[l.test], l.text)
	}
	return own
}

// unfinished returns the tests of the packages in state that started and did not end. go test gives the pass
// of a binary that exits 0 inside a test to that test, so a pass or skip with no result line counts as open.
func (t *testRun) unfinished(state string) []string {
	var names []string
	for _, pkg := range t.packages {
		if t.state[pkg.ImportPath] != state {
			continue
		}
		names = append(names, t.tally.Tests(pkg.ImportPath, "")...)
		own := t.own(pkg.ImportPath)
		for _, result := range []string{"pass", "skip"} {
			for _, test := range t.tally.Tests(pkg.ImportPath, result) {
				if _, line, _ := testjson.SplitAtResult(own[test], test); line == nil {
					names = append(names, test)
				}
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// report writes the run's fault, the state and output of each package that did not pass with a test, and what
// the go command printed outside any package. It drops a passed test's output up to its result line.
func (t *testRun) report(b *strings.Builder) {
	if t.fault != "" {
		fmt.Fprintf(b, "the run cannot be read: %s\n", t.fault)
	}
	for _, pkg := range t.packages {
		state := t.state[pkg.ImportPath]
		if state == packagePassed || state == packageNoFiles {
			continue
		}
		fmt.Fprintf(b, "=== %s %s\n", pkg.ImportPath, state)
		if state == packageTimedOut {
			fmt.Fprintf(b, "its limit was %v", t.limits[pkg.ImportPath].Round(time.Millisecond))
			if took, ok := t.before[pkg.ImportPath]; ok {
				fmt.Fprintf(b, ": %d times its %v before the change, and at least the floor", limitFactor, took.Round(time.Millisecond))
			}
			b.WriteString("\n")
		}
		if state == packageNoTests {
			continue
		}
		lines, own := t.output[pkg.ImportPath], t.own(pkg.ImportPath)
		// dropped counts, for each test that passed or skipped, its output up to its result line.
		dropped := map[string]int{}
		for _, result := range []string{"pass", "skip"} {
			for _, test := range t.tally.Tests(pkg.ImportPath, result) {
				if before, line, _ := testjson.SplitAtResult(own[test], test); line != nil {
					dropped[test] = len(before) + len(line)
				}
			}
		}
		for _, l := range lines {
			if dropped[l.test] > 0 {
				dropped[l.test]--
				continue
			}
			b.WriteString(l.text)
		}
	}
	b.WriteString(strings.Join(t.plain, ""))
}

// listing returns go list's entries for the named packages, their tests and everything those link, under
// config. Only a listing of the tree as it was copied is kept.
func (w *worker) listing(ctx context.Context, config configuration, patterns []string, changed bool) ([]listed, error) {
	key := config.name + "\x00" + strings.Join(patterns, " ")
	if entries, ok := w.listings[key]; ok && !changed {
		return entries, nil
	}
	args := slices.Concat([]string{"-deps", "-test"}, config.flags, []string{"--"}, patterns)
	entries, err := goList(ctx, w.tree.dir, config.environment(w.tree.run.env), args...)
	if err == nil && !changed {
		w.listings[key] = entries
	}
	return entries, err
}

// A reach is how far the go test run of a mutant's packages takes its file.
type reach int

const (
	reachNone   reach = iota // no package the run builds holds the file
	reachBuilt               // a package the run builds holds it, and no test binary links that package
	reachTested              // a test binary of a named package links a package that holds it
)

// compiled returns how far the go test run of entries' patterns takes file, a path from the tree's root, and
// whether go list names the file in an entry's files.
func (w *worker) compiled(entries []listed, file string) (r reach, known bool) {
	path := filepath.Join(w.tree.dir, file)
	// go list names each file from its package's directory.
	names := func(e listed, lists ...[]string) bool {
		return slices.ContainsFunc(slices.Concat(lists...), func(name string) bool {
			return filepath.Join(e.Dir, filepath.FromSlash(name)) == path
		})
	}
	var holders []string
	for _, e := range entries {
		if e.Dir == "" || !strings.HasPrefix(path, e.Dir+string(filepath.Separator)) {
			continue
		}
		// A package that fails to load still holds the file, so a mutant that breaks the build reads NOBUILD.
		if names(e, e.buildFiles()) {
			holders = append(holders, e.ImportPath)
		}
		if names(e, e.TestGoFiles, e.XTestGoFiles, e.IgnoredGoFiles, e.IgnoredOtherFiles) {
			known = true
		}
	}
	if len(holders) == 0 {
		return reachNone, known
	}
	// A test binary that fails to load still links the file, so the mutant is judged.
	for _, e := range entries {
		if testBinary(entries, e) && slices.ContainsFunc(holders, func(holder string) bool { return slices.Contains(e.Deps, holder) }) {
			return reachTested, true
		}
	}
	return reachBuilt, true
}

// testBinary reports whether e is the test binary of a package among entries. A command in a directory named
// like a test binary has a directory of its own, and is none.
func testBinary(entries []listed, e listed) bool {
	tested, ok := strings.CutSuffix(e.ImportPath, ".test")
	return ok && e.Name == "main" && slices.ContainsFunc(entries, func(p listed) bool {
		return p.ImportPath == tested && p.Dir == e.Dir && len(p.TestGoFiles)+len(p.XTestGoFiles) > 0
	})
}
