package schema

import (
	"fmt"
	"slices"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

// Option configures a load by [Load], [LoadString] or [LoadSourcesWithEntry].
// A load refuses an option it does not take with an error, with no diagnostic
// code, that names the option and the load.
type Option func(*loadConfig)

// optionKind names the constructor that built an [Option], so a load can refuse
// one it does not take.
type optionKind uint8

const (
	optModuleRoot optionKind = iota
	optSourcesOnly
	optSyntheticRoot
	optImportsAllowed
	optCaptureSources
	optCaptureHostPaths
	optRootOrigin
	optWarnings
)

var optionNames = [...]string{
	optModuleRoot:       "WithModuleRoot",
	optSourcesOnly:      "WithSourcesOnly",
	optSyntheticRoot:    "WithSyntheticRoot",
	optImportsAllowed:   "WithImportsAllowed",
	optCaptureSources:   "CaptureSources",
	optCaptureHostPaths: "CaptureHostPaths",
	optRootOrigin:       "ModuleRoot",
	optWarnings:         "WithWarnings",
}

// loadConfig holds configuration for schema loading.
type loadConfig struct {
	given           []optionKind // every option passed, in argument order
	moduleRoot      string
	syntheticRoot   string
	sourceRegistry  *source.Registry
	disallowImports bool
	sourcesOnly     bool
	sourcesOut      *Sources
	hostPathsOut    *map[location.SourceID]string
	// moduleRootOrigin is the origin the module's own programs found
	// moduleRoot by (loadopt.ModuleRoot). WithModuleRoot clears it, so the
	// option passed last names both the root and its origin.
	moduleRootOrigin string
	warnings         func(diag.Issue)
	// syntheticRootSet separates "WithSyntheticRoot not passed" from
	// "WithSyntheticRoot passed an empty root", which is an error rather than
	// a no-op.
	syntheticRootSet bool
}

// loadIssueLimit is the most failures one load collects. A Fatal that ends the
// load joins them past it.
const loadIssueLimit = 100

// newLoadConfig applies opts to a new loadConfig.
func newLoadConfig(opts []Option) *loadConfig {
	cfg := &loadConfig{}
	for _, opt := range opts {
		opt(cfg)
	}
	return cfg
}

// gave reports whether the load was passed an option of kind k.
func (c *loadConfig) gave(k optionKind) bool {
	return slices.Contains(c.given, k)
}

// refuse returns an error naming the first option, in argument order, that the
// load call does not take, or nil when it takes every option it was given.
func (c *loadConfig) refuse(call string, takes ...optionKind) error {
	for _, g := range c.given {
		taken := false
		for _, t := range takes {
			taken = taken || g == t
		}
		if !taken {
			return fmt.Errorf("schema.%s does not take the %s option", call, optionNames[g])
		}
	}
	return nil
}

// WithModuleRoot sets the root directory for module-style imports. [Load] and
// [LoadSourcesWithEntry] take it, and there an empty root sets no root.
// [LoadString], which has no root, refuses it whatever root it names, and so
// does a load given [WithSyntheticRoot], whose root stands in for this one. Under
// [LoadSourcesWithEntry] a relative source key resolves under the root.
//
// It is the first rung of the ladder [Load] resolves a root by: this option,
// then the directory of the nearest ancestor holding a yammm.mod
// marker file, then the entry schema's own directory. The language server
// resolves its root by the same ladder.
//
// Under a non-empty root no marker is read at all — not even a malformed one, which
// would otherwise fail the load. That is what "explicit wins" means: a caller
// can always override a marker it did not put there. [Load] refuses a root that
// is not a directory it can open with a Fatal E_LOAD_IO_FAILURE, whether or not
// the schema imports anything, and [LoadSourcesWithEntry] refuses one that is a
// file or lies under one before it reads a source. Any other load opens its root at the first import
// that needs it, and a root that is on disk and cannot be opened is one Fatal
// E_LOAD_IO_FAILURE at that import, whatever the root's origin. The yammm-lsp
// server alone opens a configured root before it reads any source.
//
// The root is the import sandbox's boundary. A discovered root therefore
// widens what a load may read: committing a marker at a repository root grants
// the loader read access to that whole subtree for imports. That widening is
// the mechanism working — it is what makes a repository-relative import
// resolve — but it is not something a marker's author should discover later.
//
// Discovery walks the canonical (symlink-resolved) ancestor chain, so a marker
// reachable only through a symlinked spelling of the entry path is invisible
// to it. Pass this option for that case.
func WithModuleRoot(root string) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optModuleRoot)
		c.moduleRoot = root
		c.moduleRootOrigin = ""
	}
}

// WithSourcesOnly selects whether imports are read only from the
// pre-registered in-memory sources: with true a miss fails with E_IMPORT_RESOLVE
// and no import is read from disk; with false, the default, a miss falls back
// to the module root on disk. Under a module root on disk the sandbox still
// judges every import before an in-memory source binds it, so the root is
// opened. A load under [WithSyntheticRoot] is
// restricted to the in-memory sources whatever this option says. It decides where an import is read from, never a source's
// identity: without a synthetic root a key is resolved on the host under the
// module root, or the working directory when the root is empty, as [Load]
// resolves a path, through symlinks and in the disk's spelling. Only [LoadSourcesWithEntry] takes it; [Load] and [LoadString] refuse
// it.
func WithSourcesOnly(only bool) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optSourcesOnly)
		c.sourcesOnly = only
	}
}

// WithSyntheticRoot names in-memory sources under root, such as
// "embedded://app", so their identities do not move with the working directory.
// The load then reads no import from disk. root has the form scheme://authority
// with an optional path; a root of another form, an absolute source key, and
// [WithModuleRoot] beside this option are refused.
func WithSyntheticRoot(root string) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optSyntheticRoot)
		c.syntheticRoot = root
		c.syntheticRootSet = true
	}
}

func init() {
	loadopt.WithImportsAllowedHook = func(allowed bool) any { return withImportsAllowed(allowed) }
	loadopt.CaptureSourcesHook = func(dst any) any { return captureSources(dst.(*Sources)) } //nolint:errcheck // loadopt.CaptureSources names *Sources
	loadopt.CaptureHostPathsHook = func(dst any) any {
		return captureHostPaths(dst.(*map[location.SourceID]string)) //nolint:errcheck // loadopt.CaptureHostPaths names the map
	}
	loadopt.ModuleRootHook = func(root, origin string) any { return moduleRootFrom(root, origin) }
}

// withImportsAllowed selects whether import declarations are processed. With
// false, the import declarations draw a single E_IMPORT_NOT_ALLOWED diagnostic
// at the first of them, one whose alias is refused counted. The rejection
// does not end the analysis: it continues with the rejected aliases deferred
// as a failed import's is, and the rejected imports are never probed or
// resolved. [LoadString] refuses the option. With true, the default, imports
// resolve normally. The module's programs reach it as loadopt.WithImportsAllowed.
func withImportsAllowed(allowed bool) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optImportsAllowed)
		c.disallowImports = !allowed
	}
}

// captureSources stores the load's source registry in *dst when the load
// starts, before it reads anything, so a load that fails early leaves *dst
// holding that load's empty registry, never an earlier load's. A failed load
// returns a zero Schema, so a caller that renders excerpts for it takes the
// sources from here. A nil dst captures nothing. The module's programs reach it
// as loadopt.CaptureSources.
func captureSources(dst *Sources) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optCaptureSources)
		c.sourcesOut = dst
	}
}

// captureHostPaths stores in *dst, when the load starts, the map the load fills
// with the host path of each file-backed source it reads or is given, so a
// caller writes a source's URI from the path the host spells rather than from
// its identity. A nil dst captures nothing. The module's programs reach it as
// loadopt.CaptureHostPaths.
func captureHostPaths(dst *map[location.SourceID]string) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optCaptureHostPaths)
		c.hostPathsOut = dst
	}
}

// moduleRootFrom is [WithModuleRoot] for a root its caller found by
// moduleroot.Resolve, with the origin that ladder gave, so the load's import
// diagnostics state where the root came from, and an explicit root is opened
// before a source is read, as [Load] opens one. Load runs the ladder itself and
// refuses it.
// The module's programs reach it as loadopt.ModuleRoot.
func moduleRootFrom(root, origin string) Option {
	return func(c *loadConfig) {
		WithModuleRoot(root)(c)
		c.given = append(c.given, optRootOrigin)
		c.moduleRootOrigin = origin
	}
}

// WithWarnings sets fn to receive every issue below failure severity the load
// draws: a Warning, Info or Hint. fn is called as each is found, in that
// order, on the goroutine that called the load and before it returns; no
// such issue is ever in the load's error. Without the option, and with a nil
// fn, such issues are discarded. Every load takes it.
func WithWarnings(fn func(diag.Issue)) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optWarnings)
		c.warnings = fn
	}
}

// startCapture gives the load its source registry at the load's entry and, when
// [captureSources] asked for it, stores the registry in the caller's dst.
func (c *loadConfig) startCapture() {
	if c.sourcesOut == nil {
		return
	}
	if c.sourceRegistry == nil {
		c.sourceRegistry = source.NewRegistry()
	}
	*c.sourcesOut = newSources(c.sourceRegistry)
}
