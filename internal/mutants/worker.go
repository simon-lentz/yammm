package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/simon-lentz/yammm/internal/testjson"
)

// header names the columns of results.tsv.
func header() []string {
	return []string{"id", "spelling", "verdict", "seconds", "worker", "failing tests", "packages", "configuration"}
}

// A worker judges its mutants one at a time in a tree of its own.
type worker struct {
	number   int
	tree     *tree
	control  *tree // an unmutated copy, made when a mutant is first stopped at a limit
	mutants  []mutant
	listings map[string][]listed // a configuration and package set to its listing of the tree as copied
	// baselines holds, for a configuration, package set, spelling and run whose
	// packages passed before the change, each package's time by import path.
	baselines map[string]map[string]time.Duration
	out       io.Writer   // work/worker.N.out
	rows      *csv.Writer // work/results.wN.tsv
}

// judge copies the checkout for each worker, runs the workers and writes
// results.tsv. It returns the run's exit status.
func (r *run) judge(ctx context.Context, stdout, stderr io.Writer) int {
	began := time.Now()
	count := min(r.workers, len(r.mutants))
	fmt.Fprintf(stdout, "mutants: %d, workers: %d\n", len(r.mutants), count)
	workers := make([]*worker, count)
	for i := range workers {
		w := &worker{number: i + 1, listings: map[string][]listed{}, baselines: map[string]map[string]time.Duration{}}
		for j := i; j < len(r.mutants); j += count {
			w.mutants = append(w.mutants, r.mutants[j])
		}
		var err error
		if w.tree, err = newTree(ctx, r, filepath.Join(r.work, fmt.Sprintf("w%d", w.number))); err != nil {
			fmt.Fprintf(stderr, "mutants: %v\n", err)
			return 1
		}
		workers[i] = w
	}
	failed := make([]error, count)
	var wg sync.WaitGroup
	for i, w := range workers {
		wg.Go(func() { failed[i] = w.work(ctx) })
	}
	wg.Wait()
	if err := errors.Join(failed...); err != nil {
		fmt.Fprintf(stderr, "mutants: %v\n", err)
		return 1
	}
	if ctx.Err() != nil {
		fmt.Fprintf(stderr, "mutants: stopped by a signal; each worker's rows are in %s\n", r.work)
		return 1
	}
	rows, err := r.merge(count)
	if err != nil {
		fmt.Fprintf(stderr, "mutants: %v\n", err)
		return 1
	}
	verdicts, seconds := map[string]int{}, 0
	for _, row := range rows {
		verdicts[row[2]]++
		n, err := strconv.Atoi(row[3])
		if err != nil {
			fmt.Fprintf(stderr, "mutants: results.tsv: %v\n", err)
			return 1
		}
		seconds += n
	}
	fmt.Fprintf(stdout, "wall clock: %ds\n", int(time.Since(began).Seconds()))
	for _, verdict := range slices.Sorted(maps.Keys(verdicts)) {
		fmt.Fprintf(stdout, "  %s: %d\n", verdict, verdicts[verdict])
	}
	fmt.Fprintf(stdout, "  run seconds, summed: %d\n", seconds)
	status := 0
	if n := verdicts[verdictError]; n > 0 {
		fmt.Fprintf(stderr, "mutants: %d row(s) are ERROR: the run could not judge them, and each log says why\n", n)
		status = 1
	}
	if n := verdicts[verdictLoaded]; n > 0 {
		fmt.Fprintf(stderr, "mutants: %d row(s) are LOADED: the host's load decided them, and each log says how; run them again when it is quiet\n", n)
		status = 1
	}
	return status
}

// merge writes results.tsv from every worker's rows, sorted by id and spelling.
func (r *run) merge(workers int) ([][]string, error) {
	var rows [][]string
	for n := 1; n <= workers; n++ {
		content, err := os.ReadFile(filepath.Join(r.work, fmt.Sprintf("results.w%d.tsv", n)))
		if err != nil {
			return nil, fmt.Errorf("the workers' rows: %w", err)
		}
		reader := csv.NewReader(bytes.NewReader(content))
		reader.Comma = '\t'
		part, err := reader.ReadAll()
		if err != nil {
			return nil, fmt.Errorf("the workers' rows: %w", err)
		}
		rows = append(rows, part...)
	}
	slices.SortFunc(rows, slices.Compare)
	var b bytes.Buffer
	writer := csv.NewWriter(&b)
	writer.Comma = '\t'
	if err := writer.WriteAll(append([][]string{header()}, rows...)); err != nil {
		return nil, fmt.Errorf("results.tsv: %w", err)
	}
	if err := os.WriteFile(filepath.Join(r.out, "results.tsv"), b.Bytes(), 0o600); err != nil {
		return nil, fmt.Errorf("results.tsv: %w", err)
	}
	return rows, nil
}

// work judges every mutant of the worker under each of its spellings. It
// returns an error only when the worker's own files cannot be written.
func (w *worker) work(ctx context.Context) error {
	work := w.tree.run.work
	out, err := os.Create(filepath.Join(work, fmt.Sprintf("worker.%d.out", w.number)))
	if err != nil {
		return fmt.Errorf("worker %d: %w", w.number, err)
	}
	defer out.Close()
	rows, err := os.Create(filepath.Join(work, fmt.Sprintf("results.w%d.tsv", w.number)))
	if err != nil {
		return fmt.Errorf("worker %d: %w", w.number, err)
	}
	defer rows.Close()
	w.out, w.rows = out, csv.NewWriter(rows)
	w.rows.Comma = '\t'
	for _, m := range w.mutants {
		for _, spell := range m.spells {
			if ctx.Err() != nil {
				return nil
			}
			began := time.Now()
			j := w.judge(ctx, m, spell)
			if ctx.Err() != nil {
				return nil
			}
			seconds := strconv.Itoa(int(time.Since(began).Seconds()))
			if j.verdict != verdictNoFold {
				head := fmt.Sprintf("id=%s spell=%s worker=%d configuration=%s TMPDIR=%s verdict=%s secs=%s\npkgs=%s\n",
					m.id, spell, w.number, j.config, w.tmp(spell), j.verdict, seconds, strings.Join(m.packages, " "))
				log := filepath.Join(w.tree.run.out, "logs", m.id+"."+spell+".log")
				if err := os.WriteFile(log, []byte(head+j.log.String()), 0o600); err != nil {
					return fmt.Errorf("worker %d: %w", w.number, err)
				}
			}
			row := []string{m.id, spell, j.verdict, seconds, fmt.Sprintf("w%d", w.number), strings.Join(j.tests, " "), strings.Join(m.packages, " "), j.config}
			if err := w.rows.Write(row); err != nil {
				return fmt.Errorf("worker %d: %w", w.number, err)
			}
			w.rows.Flush()
			if err := w.rows.Error(); err != nil {
				return fmt.Errorf("worker %d: %w", w.number, err)
			}
			fmt.Fprintf(w.out, "%s %s %s %ss\n", m.id, spell, j.verdict, seconds)
		}
	}
	return nil
}

// tmp returns the TMPDIR of a spelling.
func (w *worker) tmp(spell string) string {
	if spell == "folded" {
		return w.tree.run.folded
	}
	return w.tree.run.asis
}

// A judgement is one mutant's row and log.
type judgement struct {
	verdict string
	config  string
	tests   []string
	log     strings.Builder
}

// judge runs one mutant under one spelling. Whatever it finds is a verdict:
// an error of the worker's own reads ERROR, with the error in the log.
func (w *worker) judge(ctx context.Context, m mutant, spell string) *judgement {
	j := &judgement{}
	if spell == "folded" && w.tree.run.folded == "" {
		j.verdict = verdictNoFold
		return j
	}
	if err := w.judgeInto(ctx, j, m, w.tmp(spell)); err != nil {
		// No test judged the mutant, whatever a run before the error failed.
		j.verdict, j.tests = verdictError, nil
		fmt.Fprintf(&j.log, "mutants: %v\n", err)
	}
	return j
}

func (w *worker) judgeInto(ctx context.Context, j *judgement, m mutant, tmp string) error {
	if err := w.restore(ctx, j, "before the mutant"); err != nil {
		return err
	}
	undo, matches, err := w.tree.mutate(m)
	if errors.Is(err, errNoMatch) {
		j.verdict = verdictNoMatch
		fmt.Fprintf(&j.log, "the search matched %d time(s) in %s, and the file is unchanged\n", matches, m.file)
		return nil
	}
	if err != nil {
		return err
	}
	if err := undo(); err != nil {
		return err
	}
	config, ok, err := w.configure(ctx, j, m)
	if err != nil || !ok {
		return err
	}
	j.config = config.name
	for _, bench := range runs(config) {
		// The benchmarks can only move a verdict the tests left open, so their
		// run before the change is made only then.
		if bench && j.verdict != verdictSurvived && j.verdict != verdictNoTest {
			break
		}
		key := config.name + "\x00" + tmp + "\x00" + strings.Join(m.packages, " ") + runName(bench)
		if _, passed := w.baselines[key]; !passed {
			base, err := w.test(ctx, w.tree, config, tmp, m.packages, bench, nil)
			if err != nil {
				return err
			}
			if base.fault != "" {
				base.report(&j.log)
				return errors.New("the run before the change cannot be read")
			}
			if !base.green() {
				j.verdict = verdictRed
				j.tests = base.failing()
				fmt.Fprintf(&j.log, "the packages do not pass before the change, so no verdict is possible%s\n", runName(bench))
				base.report(&j.log)
				return w.restore(ctx, j, "after the run before the change")
			}
			if err := w.restore(ctx, j, "after the run before the change"); err != nil {
				return err
			}
			w.baselines[key] = base.elapsed
		}
		undo, matches, err := w.tree.mutate(m)
		if err != nil {
			return err
		}
		if !bench {
			fmt.Fprintf(&j.log, "applied to %s (%d match(es))\n", m.file, matches)
		}
		err = w.judgeChanged(ctx, j, m, config, tmp, bench, w.baselines[key])
		if undoErr := undo(); undoErr != nil {
			return errors.Join(err, undoErr)
		}
		if err != nil {
			return err
		}
		if err := w.restore(ctx, j, "after the mutant"+runName(bench)); err != nil {
			return err
		}
		if !bench && j.verdict == verdictTimeout {
			if err := w.pair(ctx, j, m, config, tmp, w.baselines[key]); err != nil {
				return err
			}
		}
	}
	return nil
}

// pair judges again a mutant whose test run was stopped at a limit. The
// mutant's tree and an unmutated copy run at once, under the same limits, so
// both meet the same load. A mutant stopped again beside a copy that passed
// hangs: TIMEOUT. One stopped again beside a copy also stopped was judged by
// the load: LOADED. A copy that fails by itself judges nothing, and the pair is
// an error. A mutant whose run beside the copy reads ERROR keeps that verdict.
// Any other that finishes beside the copy is judged again alone, since a run
// beside the copy shares what no gate run shares; stopped again, it hangs
// beside a copy that passed and is LOADED beside one that was stopped.
func (w *worker) pair(ctx context.Context, j *judgement, m mutant, config configuration, tmp string, before map[string]time.Duration) error {
	fmt.Fprintf(&j.log, "\nstopped at the limit, so run again beside an unmutated copy under the same limits:\n")
	if w.control == nil {
		control, err := newTree(ctx, w.tree.run, w.tree.dir+".control")
		if err != nil {
			return err
		}
		// The copy is made at the first stop, so the checkout may have moved
		// since the worker's tree was copied.
		if name, differs := w.tree.differsFrom(control); differs {
			return fmt.Errorf("the unmutated copy's %s is not the worker's tree's, so the checkout changed during the run", name)
		}
		w.control = control
	}
	if err := w.restoreTree(ctx, j, w.control, "before the control"); err != nil {
		return err
	}
	var changed, control *testRun
	err := w.mutated(ctx, j, m, "after the mutant's run beside the control", func() error {
		var changedErr, controlErr error
		var wg sync.WaitGroup
		wg.Go(func() { changed, changedErr = w.test(ctx, w.tree, config, tmp, m.packages, false, before) })
		wg.Go(func() { control, controlErr = w.test(ctx, w.control, config, tmp, m.packages, false, before) })
		wg.Wait()
		return errors.Join(changedErr, controlErr)
	})
	if err != nil {
		return err
	}
	if err := w.restoreTree(ctx, j, w.control, "after the control"); err != nil {
		return err
	}
	switch control.verdict() {
	case verdictSurvived, verdictNoTest, verdictTimeout:
	default:
		logCopy(j, control)
		return errors.New("the unmutated copy did not pass beside the mutant and was not stopped, so the pair judges nothing")
	}
	w.take(j, changed)
	logCopy(j, control)
	if j.verdict == verdictError {
		return nil
	}
	if j.verdict != verdictTimeout {
		fmt.Fprintf(&j.log, "\nit finished beside the copy, so the host stopped it the first time; run it again alone:\n")
		var alone *testRun
		err := w.mutated(ctx, j, m, "after the mutant's run alone", func() error {
			var err error
			alone, err = w.test(ctx, w.tree, config, tmp, m.packages, false, before)
			return err
		})
		if err != nil {
			return err
		}
		w.take(j, alone)
		if j.verdict != verdictTimeout {
			return nil
		}
	}
	if control.green() {
		fmt.Fprintf(&j.log, "the unmutated copy passed beside it, so the mutant hangs\n")
	} else {
		j.verdict = verdictLoaded
		fmt.Fprintf(&j.log, "the unmutated copy was stopped at its limit beside it, so the host's load decided; run the mutant again when the host is quiet\n")
	}
	return nil
}

// logCopy writes the unmutated copy's run beside the mutant: each package's
// time against its limit, then its report.
func logCopy(j *judgement, control *testRun) {
	fmt.Fprintf(&j.log, "\nthe unmutated copy beside it:\n")
	for _, pkg := range control.packages {
		if took, ok := control.elapsed[pkg.ImportPath]; ok {
			fmt.Fprintf(&j.log, "the copy's %s ran %v of its limit of %v\n", pkg.ImportPath, took.Round(time.Millisecond), control.limits[pkg.ImportPath].Round(time.Millisecond))
		}
	}
	control.report(&j.log)
}

// mutated runs fn with m applied to the worker's tree, then undoes m and
// restores the tree, noting in the log what differed after.
func (w *worker) mutated(ctx context.Context, j *judgement, m mutant, after string, fn func() error) error {
	undo, _, err := w.tree.mutate(m)
	if err != nil {
		return err
	}
	err = fn()
	if undoErr := undo(); undoErr != nil {
		return errors.Join(err, undoErr)
	}
	if err != nil {
		return err
	}
	return w.restore(ctx, j, after)
}

// runs returns the test runs a configuration's gate makes: its tests, then,
// where scripts/test.sh runs them, its benchmarks.
func runs(config configuration) []bool {
	if config.bench {
		return []bool{false, true}
	}
	return []bool{false}
}

// runName names the benchmark run in a log line; the test run needs no name.
func runName(bench bool) string {
	if bench {
		return " (the benchmark run)"
	}
	return ""
}

// judgeChanged builds and tests the tree that holds the mutant. The benchmark
// run comes after a test run that left the verdict SURVIVED or NOTEST, and its
// verdict replaces that one unless it is NOTEST, or SURVIVED where the tests
// left SURVIVED.
func (w *worker) judgeChanged(ctx context.Context, j *judgement, m mutant, config configuration, tmp string, bench bool, before map[string]time.Duration) error {
	if !bench {
		env := setEnv(config.environment(w.tree.run.env), "TMPDIR", tmp)
		failed, text, err := buildTree(ctx, w.tree.dir, env, config.flags)
		if err != nil {
			return err
		}
		if len(failed) > 0 {
			j.verdict = verdictNoBuild
			fmt.Fprintf(&j.log, "the changed tree does not build, so no test judges it\n%s", text)
			return nil
		}
	}
	changed, err := w.test(ctx, w.tree, config, tmp, m.packages, bench, before)
	if err != nil {
		return err
	}
	verdict := changed.verdict()
	if bench {
		fmt.Fprintf(&j.log, "each benchmark, once, as scripts/test.sh runs them:\n")
		switch verdict {
		case verdictSurvived, verdictNoTest:
			fmt.Fprintf(&j.log, "every benchmark passed\n")
			// A benchmark that ran judged the change, where no test did.
			if verdict == verdictSurvived {
				j.verdict = verdictSurvived
			}
			changed.report(&j.log)
			return nil
		case verdictError:
		case verdictTimeout:
			// scripts/test.sh fails a benchmark binary stopped at its limit.
			verdict = verdictKilled
			j.tests = changed.unfinished(packageTimedOut)
			fmt.Fprintf(&j.log, "a benchmark binary ran to the gate's limit of %v\n", w.tree.run.bench)
		default:
			j.tests = changed.failing()
		}
		j.verdict = verdict
		changed.report(&j.log)
		return nil
	}
	w.take(j, changed)
	return nil
}

// buildTree runs go build -json over every package of the tree in dir and
// returns the packages the go command names in a build-fail event, sorted,
// with what it printed. It fails when the exit status and the events disagree:
// an exit that is not 0 with no package named says nothing about the change.
func buildTree(ctx context.Context, dir string, env, flags []string) (failed []string, text string, err error) {
	var stdout, stderr bytes.Buffer
	code, err := goCommand(ctx, dir, env, &stdout, &stderr, slices.Concat([]string{"build", "-json"}, flags, []string{"./..."})...)
	if err != nil {
		return nil, "", err
	}
	var out strings.Builder
	err = testjson.Read(&stdout, func(e testjson.Event) {
		switch e.Action {
		case "build-output":
			out.WriteString(e.Output)
		case "build-fail":
			failed = append(failed, e.ImportPath)
		}
	}, func(line string) { out.WriteString(line + "\n") })
	if err != nil {
		return nil, "", fmt.Errorf("go build: %w", err)
	}
	out.Write(stderr.Bytes())
	slices.Sort(failed)
	failed = slices.Compact(failed)
	if (code == 0) != (len(failed) == 0) {
		return nil, "", fmt.Errorf("go build exited %d and named %d package(s) that failed to build\n%s", code, len(failed), out.String())
	}
	return failed, out.String(), nil
}

// take gives j the verdict of a test run over the changed tree, with its
// tests and its report, in place of any earlier run's.
func (w *worker) take(j *judgement, changed *testRun) {
	j.verdict, j.tests = changed.verdict(), nil
	switch j.verdict {
	case verdictError:
	case verdictTimeout:
		j.tests = changed.unfinished(packageTimedOut)
	case verdictSurvived:
		fmt.Fprintf(&j.log, "every named package passed, and nothing in them asserts what the change changed\n")
	case verdictNoTest:
		fmt.Fprintf(&j.log, "every named package passed and none ran a test, so nothing judged the change\n")
	default:
		j.tests = changed.failing()
	}
	changed.report(&j.log)
}

// configure chooses the configuration m is judged under: the first in which a
// test binary of its packages links its file, in the tree as copied or, failing
// that, in the tree that holds the mutant; when no configuration has one, the
// first in which the go test run of its packages builds the file, in the same
// order. A file go list does not name is judged under the plain build when it
// is not Go or [goIgnores] holds it to no package. ok is false when err is not
// nil, or when the file reads NOTCOMPILED, which j then holds.
func (w *worker) configure(ctx context.Context, j *judgement, m mutant) (config configuration, ok bool, err error) {
	known := filepath.Ext(m.file) == ".go" && !goIgnores(m.file)
	var built *configuration
	for _, changed := range []bool{false, true} {
		config, r, named, err := w.compiledUnder(ctx, m, changed)
		switch {
		case err != nil:
			return config, false, err
		case r == reachTested:
			return config, true, nil
		case r == reachBuilt && built == nil:
			built = &config
		}
		if known = known || named; !known {
			return configurations()[0], true, nil
		}
	}
	if built != nil {
		return *built, true, nil
	}
	j.verdict = verdictNotCompiled
	fmt.Fprintf(&j.log, "no go test run of the named packages compiles %s on this host, before or after the change, under any configuration\n", m.file)
	return config, false, nil
}

// goIgnores reports whether file or a directory on its path is named testdata
// or begins with "." or "_", which `go help packages` says the go command
// ignores. It reads no build, so a Go file outside every package for another
// reason, as in a nested module, still reads NOTCOMPILED.
func goIgnores(file string) bool {
	for part := range strings.SplitSeq(filepath.ToSlash(file), "/") {
		if part == "testdata" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") {
			return true
		}
	}
	return false
}

// compiledUnder returns how far the go test run of m's packages takes m's
// file, in the tree as copied or with the mutant applied, with the first
// configuration in which a test binary links it or, when none does, the first
// in which the run builds it; and whether go list names the file under any.
func (w *worker) compiledUnder(ctx context.Context, m mutant, changed bool) (config configuration, r reach, known bool, err error) {
	if changed {
		undo, _, mutateErr := w.tree.mutate(m)
		if mutateErr != nil {
			return config, reachNone, false, mutateErr
		}
		defer func() { err = errors.Join(err, undo()) }()
	}
	for _, c := range configurations() {
		entries, err := w.listing(ctx, c, m.packages, changed)
		if err != nil {
			return config, reachNone, false, err
		}
		if err := w.ownRoots(c, entries); err != nil {
			return config, reachNone, false, err
		}
		got, named := w.compiled(entries, m.file)
		if got == reachTested {
			return c, reachTested, true, nil
		}
		if got == reachBuilt && r == reachNone {
			config, r = c, reachBuilt
		}
		known = known || named
	}
	return config, r, known, nil
}

// ownRoots fails when a package the listing names, and does not list only as
// a dependency, lies outside the worker's tree: no run in the tree judges it.
func (w *worker) ownRoots(config configuration, entries []listed) error {
	for _, e := range entries {
		if e.DepOnly || e.Dir == w.tree.dir || strings.HasPrefix(e.Dir, w.tree.dir+string(filepath.Separator)) {
			continue
		}
		reason := "its directory is " + strconv.Quote(e.Dir)
		if e.Error != nil {
			reason = e.Error.Err
		}
		return fmt.Errorf("the %s listing names %s outside the worker's tree: %s", config.name, e.ImportPath, reason)
	}
	return nil
}

// restore holds the tree to what was copied and notes in the log what differed.
func (w *worker) restore(ctx context.Context, j *judgement, when string) error {
	return w.restoreTree(ctx, j, w.tree, when)
}

// restoreTree holds t, the worker's tree or its unmutated copy, to what was
// copied and notes in the log what differed.
func (w *worker) restoreTree(ctx context.Context, j *judgement, t *tree, when string) error {
	differed, err := t.restore(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", when, err)
	}
	if len(differed) > 0 {
		fmt.Fprintf(&j.log, "the tree differed from the checkout %s and was restored: %s\n", when, strings.Join(differed, " "))
		fmt.Fprintf(w.out, "w%d: the tree differed %s and was restored: %s\n", w.number, when, strings.Join(differed, " "))
	}
	return nil
}
