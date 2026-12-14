package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type mutant struct {
	id       string
	file     string // cleaned and slash-separated, from the checkout's root, as git lists it
	search   []byte
	replace  []byte
	spells   []string
	packages []string // as go test takes them, in the order results.tsv prints
}

// words splits text at every run of ASCII white space. A non-ASCII space is part of a word, as a shell reads
// it.
func words(text []byte) []string {
	return strings.FieldsFunc(string(text), func(r rune) bool { return strings.ContainsRune(" \t\n\r\v\f", r) })
}

// readMutants reads every mutant of dir, sorted by id, or names in one refusal each mutant that breaks a
// rule.
func readMutants(ctx context.Context, r *run, dir string) ([]mutant, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, refusef("the mutants directory: %v", err)
	}
	sets := &packageSets{run: r, named: map[string][]string{}}
	var mutants []mutant
	var faults []string
	for _, e := range entries {
		// A directory reached through a link is a mutant too.
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, e.Name())); err != nil || !info.IsDir() {
			continue
		}
		m, err := readMutant(ctx, r, sets, dir, e.Name())
		if err != nil {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("reading the mutants: %w", context.Cause(ctx))
			}
			faults = append(faults, fmt.Sprintf("mutant %s %v", printable(e.Name()), err))
			continue
		}
		mutants = append(mutants, m)
	}
	if len(faults) > 0 {
		return nil, refusef("%s", strings.Join(faults, "\n"))
	}
	if len(mutants) == 0 {
		return nil, refusef("no mutants in %s", dir)
	}
	slices.SortFunc(mutants, func(a, b mutant) int { return strings.Compare(a.id, b.id) })
	return mutants, nil
}

func printable(name string) string {
	if strings.ContainsFunc(name, func(r rune) bool { return r == utf8.RuneError || !unicode.IsPrint(r) }) {
		return fmt.Sprintf("%q", name)
	}
	return name
}

func readMutant(ctx context.Context, r *run, sets *packageSets, dir, id string) (mutant, error) {
	m := mutant{id: id}
	// The id names a log file and is a cell of results.tsv, which is read as text.
	if printable(id) != id {
		return m, errors.New("has a name that is not printable text")
	}
	parts := map[string][]byte{}
	for _, name := range []string{"file", "search", "replace", "spell", "pkgs"} {
		path := filepath.Join(dir, id, name)
		// A read that opens a FIFO blocks until a writer comes.
		if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
			return m, fmt.Errorf("has a %s file that is not a regular file", name)
		}
		content, err := os.ReadFile(path)
		switch {
		case err == nil:
			parts[name] = content
		case errors.Is(err, os.ErrNotExist) && name == "pkgs":
		case errors.Is(err, os.ErrNotExist):
			return m, fmt.Errorf("has no %s file", name)
		default:
			return m, fmt.Errorf("has a %s file that cannot be read: %w", name, err)
		}
	}
	spelled := string(parts["file"])
	m.search, m.replace = parts["search"], parts["replace"]
	if !filepath.IsLocal(spelled) || strings.ContainsRune(spelled, 0) {
		return m, fmt.Errorf("names %q, which is no path inside the checkout", spelled)
	}
	// The path is opened as spelled, so a trailing separator still names no file.
	if info, err := os.Lstat(r.checkout + string(filepath.Separator) + filepath.FromSlash(spelled)); err != nil || !info.Mode().IsRegular() {
		return m, fmt.Errorf("names %q, which the checkout does not hold as a regular file", spelled)
	}
	// A report names the file as git lists it on every host.
	m.file = filepath.ToSlash(filepath.Clean(spelled))
	if !slices.Contains(r.tracked, m.file) && !slices.Contains(r.others, m.file) {
		return m, fmt.Errorf("names %q, which git ignores or does not list in the checkout, so no worker's copy holds it", m.file)
	}
	if len(m.search) == 0 {
		return m, errors.New("has an empty search file, which names no site")
	}
	m.spells = words(parts["spell"])
	if len(m.spells) == 0 {
		return m, errors.New("has a spell file that names no spelling")
	}
	for i, spell := range m.spells {
		if spell != "asis" && spell != "folded" {
			return m, fmt.Errorf("names an unknown spelling %q", spell)
		}
		if slices.Contains(m.spells[:i], spell) {
			return m, fmt.Errorf("names the spelling %s twice", spell)
		}
	}
	var err error
	if pkgs, ok := parts["pkgs"]; ok {
		m.packages, err = sets.namedBy(ctx, words(pkgs))
	} else {
		m.packages, err = sets.computed(ctx, m.file)
	}
	return m, err
}

// A listed is the part of a go list -json entry this program reads.
type listed struct {
	ImportPath   string
	Dir          string
	Name         string
	GoFiles      []string
	CgoFiles     []string
	SFiles       []string
	CFiles       []string
	CXXFiles     []string
	HFiles       []string
	SysoFiles    []string
	MFiles       []string
	FFiles       []string
	SwigFiles    []string
	SwigCXXFiles []string
	EmbedFiles   []string
	TestGoFiles  []string
	XTestGoFiles []string
	// Only the package's own test binary links these.
	TestEmbedFiles  []string
	XTestEmbedFiles []string
	InvalidGoFiles  []string // files the build takes and cannot load
	// The files the host's build leaves out.
	IgnoredGoFiles    []string
	IgnoredOtherFiles []string
	Imports           []string
	Deps              []string
	DepOnly           bool // listed only as a dependency of a named package
	Error             *struct{ Err string }
}

// buildFiles are the files e's build takes: its sources, the files it embeds and the Go files it cannot load.
func (e listed) buildFiles() []string {
	return slices.Concat(e.GoFiles, e.CgoFiles, e.SFiles, e.CFiles, e.CXXFiles, e.HFiles, e.SysoFiles, e.MFiles, e.FFiles, e.SwigFiles, e.SwigCXXFiles, e.EmbedFiles, e.InvalidGoFiles)
}

// listFields are the fields of listed, as go list's -json flag takes them.
const listFields = "ImportPath,Dir,Name,GoFiles,CgoFiles,SFiles,CFiles,CXXFiles,HFiles,SysoFiles,MFiles,FFiles,SwigFiles,SwigCXXFiles,EmbedFiles,TestGoFiles,XTestGoFiles,TestEmbedFiles,XTestEmbedFiles,InvalidGoFiles,IgnoredGoFiles,IgnoredOtherFiles,Imports,Deps,DepOnly,Error"

// goList runs go list -e in dir. Without -e, one package that cannot load leaves the whole call with no
// entry.
func goList(ctx context.Context, dir string, env []string, args ...string) ([]listed, error) {
	var stdout, stderr bytes.Buffer
	args = append([]string{"list", "-e", "-json=" + listFields}, args...)
	code, err := goCommand(ctx, dir, env, &stdout, &stderr, args...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("go %s: exit %d\n%s", strings.Join(args, " "), code, bytes.TrimSpace(stderr.Bytes()))
	}
	var entries []listed
	for dec := json.NewDecoder(&stdout); ; {
		var e listed
		if err := dec.Decode(&e); errors.Is(err, io.EOF) {
			return entries, nil
		} else if err != nil {
			return nil, fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
		}
		entries = append(entries, e)
	}
}

// packageSets answers which packages judge a mutant. It lists the checkout once under each configuration, and
// each distinct pkgs file's words once.
type packageSets struct {
	run     *run
	tracked []listed // the packages that hold a tracked Go file
	// links maps a tracked package's directory to the import path of every package a go test run of it links
	// under some configuration. One with no test files is missing from its own entry.
	links map[string]map[string]bool
	// holders maps a file to the import paths of the packages whose build takes it under some configuration,
	// and testTaken to the directories of the packages whose tests take it.
	holders, testTaken map[string]map[string]bool
	// parsers holds the directories of the tracked packages whose go test run reads Go source: its code or
	// tests import go/parser, or it links a tracked package whose code does.
	parsers map[string]bool
	loaded  bool
	named   map[string][]string // a pkgs file's words, joined, to its packages
}

// load lists the checkout's packages once. It leaves out a package with no tracked Go file, as
// scripts/packages.sh leaves it out of the suite.
func (s *packageSets) load(ctx context.Context) error {
	if s.loaded {
		return nil
	}
	entries, err := goList(ctx, s.run.checkout, s.run.env, "./...")
	if err != nil {
		return err
	}
	dirs := map[string]bool{}
	for _, name := range s.run.tracked {
		if strings.HasSuffix(name, ".go") {
			dirs[filepath.Join(s.run.checkout, filepath.FromSlash(filepath.ToSlash(filepath.Dir(name))))] = true
		}
	}
	for _, e := range entries {
		if dirs[e.Dir] {
			s.tracked = append(s.tracked, e)
		}
	}
	s.links, s.holders, s.testTaken, s.parsers = map[string]map[string]bool{}, map[string]map[string]bool{}, map[string]map[string]bool{}, map[string]bool{}
	parsing := map[string]bool{} // the import paths of tracked packages whose code imports go/parser
	// A file only a tagged build holds reaches its judges through that configuration's listing alone.
	for _, c := range configurations() {
		args := slices.Concat([]string{"-test"}, c.flags, []string{"./..."})
		builds, err := goList(ctx, s.run.checkout, c.environment(s.run.env), args...)
		if err != nil {
			return fmt.Errorf("listing the checkout's tests under the %s configuration: %w", c.name, err)
		}
		for _, e := range builds {
			if !dirs[e.Dir] {
				continue
			}
			for _, dep := range e.Deps {
				if path, ok := linkedPath(dep); ok {
					addTo(s.links, e.Dir, path)
				}
			}
			for _, name := range e.buildFiles() {
				addTo(s.holders, filepath.Join(e.Dir, filepath.FromSlash(name)), e.ImportPath)
			}
			for _, name := range slices.Concat(e.TestGoFiles, e.XTestGoFiles, e.TestEmbedFiles, e.XTestEmbedFiles) {
				addTo(s.testTaken, filepath.Join(e.Dir, filepath.FromSlash(name)), e.Dir)
			}
			// Every test binary links go/parser through the testing package, so only a package's own import
			// of it marks a reader.
			if slices.Contains(e.Imports, goParser) {
				s.parsers[e.Dir] = true
				if !strings.Contains(e.ImportPath, " [") {
					parsing[e.ImportPath] = true
				}
			}
		}
	}
	for dir := range s.links {
		if s.linksAny(dir, parsing) {
			s.parsers[dir] = true
		}
	}
	s.loaded = true
	return nil
}

// linkedPath returns the import path of the package a go list -test dependency names, and false for one that
// is no package of the checkout. go list spells a recompiled package "q [p.test]", and p's external tests
// "p_test [p.test]".
func linkedPath(dep string) (string, bool) {
	path, binary, recompiled := strings.Cut(dep, " [")
	if recompiled {
		if tested, ok := strings.CutSuffix(path, "_test"); ok && binary == tested+".test]" {
			return "", false
		}
	}
	return path, true
}

func addTo(m map[string]map[string]bool, key, value string) {
	if m[key] == nil {
		m[key] = map[string]bool{}
	}
	m[key][value] = true
}

// dotPath spells a package directory of the checkout as go test takes it.
func (s *packageSets) dotPath(dir string) string {
	rel, err := filepath.Rel(s.run.checkout, dir)
	if err != nil || rel == "." {
		return "."
	}
	return "./" + filepath.ToSlash(rel)
}

// computed returns the set of a mutant with no pkgs file, by the rules the package doc states. The docs
// package is always in it, since its tests judge claims about packages it does not import.
func (s *packageSets) computed(ctx context.Context, file string) ([]string, error) {
	if err := s.load(ctx); err != nil {
		return nil, err
	}
	path := filepath.Join(s.run.checkout, filepath.FromSlash(file))
	holders := map[string]bool{}
	for _, e := range s.tracked {
		if s.holders[path][e.ImportPath] {
			holders[e.ImportPath] = true
		}
	}
	tested := maps.Clone(s.testTaken[path])
	if tested == nil {
		tested = map[string]bool{}
	}
	every := len(holders)+len(tested) == 0
	readsGo := strings.HasSuffix(file, ".go")
	docs := filepath.Join(s.run.checkout, "docs")
	var set []string
	for _, e := range s.tracked {
		if every || holders[e.ImportPath] || tested[e.Dir] || e.Dir == docs || s.linksAny(e.Dir, holders) || (readsGo && s.parsers[e.Dir]) {
			set = append(set, s.dotPath(e.Dir))
		}
	}
	slices.Sort(set)
	return set, nil
}

// goParser is the import that marks a package whose tests read Go source by its path.
const goParser = "go/parser"

func (s *packageSets) linksAny(dir string, paths map[string]bool) bool {
	for path := range paths {
		if s.links[dir][path] {
			return true
		}
	}
	return false
}

// namedBy returns the words of a pkgs file, each checked to match a package directory of the checkout. Each
// is listed alone, since go list only warns about a word that matches no package.
func (s *packageSets) namedBy(ctx context.Context, patterns []string) ([]string, error) {
	key := strings.Join(patterns, " ")
	if set, ok := s.named[key]; ok {
		return set, nil
	}
	if len(patterns) == 0 {
		return nil, errors.New("has a pkgs file that names no package")
	}
	for _, p := range patterns {
		if strings.HasPrefix(p, "-") {
			return nil, fmt.Errorf("has a pkgs file that names %q, which go test would read as a flag", p)
		}
		// In a worker's copy such a word would name the checkout's package, or one outside both.
		if filepath.IsAbs(p) || slices.Contains(strings.Split(filepath.ToSlash(p), "/"), "..") {
			return nil, fmt.Errorf("has a pkgs file that names %q, which no worker's copy can read as its own package", p)
		}
	}
	var entries []listed
	for _, p := range patterns {
		matched, err := goList(ctx, s.run.checkout, s.run.env, "--", p)
		if err != nil {
			return nil, fmt.Errorf("has a pkgs file go list cannot read: %w", err)
		}
		if len(matched) == 0 {
			return nil, fmt.Errorf("has a pkgs file whose word %q matches no package", p)
		}
		entries = append(entries, matched...)
	}
	for _, e := range entries {
		inside, err := within(s.run.checkout, e.Dir)
		if err != nil || !inside {
			return nil, fmt.Errorf("has a pkgs file that names %s, which is no package directory of the checkout", e.ImportPath)
		}
		if len(e.GoFiles)+len(e.CgoFiles)+len(e.TestGoFiles)+len(e.XTestGoFiles)+len(e.IgnoredGoFiles) == 0 {
			return nil, fmt.Errorf("has a pkgs file that names %s, a directory with no Go file", e.ImportPath)
		}
	}
	s.named[key] = patterns
	return patterns, nil
}
