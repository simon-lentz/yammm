package schema

import (
	"fmt"
	"slices"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

// Option configures a load by [Load], [LoadString] or [LoadSourcesWithEntry]. A load refuses an option it
// does not take with an error, with no diagnostic code, that names the option and the load.
type Option func(*loadConfig)

// optionKind names the constructor that built an [Option], so a load can refuse one it does not take.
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

type loadConfig struct {
	given           []optionKind // every option passed, in argument order
	moduleRoot      string
	syntheticRoot   string
	sourceRegistry  *source.Registry
	disallowImports bool
	sourcesOnly     bool
	sourcesOut      *Sources
	hostPathsOut    *map[location.SourceID]string
	// moduleRootOrigin is the origin loadopt.ModuleRoot states. WithModuleRoot clears it, so the option
	// passed last names both the root and its origin.
	moduleRootOrigin string
	warnings         func(diag.Issue)
	// syntheticRootSet tells an empty root, which is an error, from no option.
	syntheticRootSet bool
}

// loadIssueLimit is the most failures one load collects. A Fatal that ends the load joins them past it.
const loadIssueLimit = 100

func newLoadConfig(opts []Option) *loadConfig {
	cfg := &loadConfig{}
	for _, opt := range opts {
		opt(cfg)
	}
	return cfg
}

func (c *loadConfig) gave(k optionKind) bool {
	return slices.Contains(c.given, k)
}

// refuse returns an error naming the first option, in argument order, that the load call does not take.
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

// WithModuleRoot sets the root directory for module-style imports, which is also the import sandbox's
// boundary and the directory a relative source key resolves under. An empty root sets none, and any other
// reads no yammm.mod marker. [LoadString] refuses the option, and so does a load given [WithSyntheticRoot].
// [Load] refuses a root it cannot open with a Fatal E_LOAD_IO_FAILURE, and [LoadSourcesWithEntry] one that is
// a file or lies under one, or that is on disk and cannot be opened for an import.
func WithModuleRoot(root string) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optModuleRoot)
		c.moduleRoot = root
		c.moduleRootOrigin = ""
	}
}

// WithSourcesOnly selects whether a load reads imports only from the in-memory sources. With true a miss
// fails with E_IMPORT_RESOLVE, and with false, the default, it falls back to the module root on disk. A
// module root on disk still judges every import first, so it is opened either way. [Load] and [LoadString]
// refuse the option.
func WithSourcesOnly(only bool) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optSourcesOnly)
		c.sourcesOnly = only
	}
}

// WithSyntheticRoot names in-memory sources under root, such as "embedded://app", so their identities do not
// move with the working directory, and the load reads no import from disk. root has the form
// scheme://authority with an optional path. A root of another form, an absolute source key, and
// [WithModuleRoot] beside this option are refused. [Load] and [LoadString] refuse the option.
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

// withImportsAllowed selects whether imports are processed. With false, the first import declaration draws
// one E_IMPORT_NOT_ALLOWED, and the analysis continues with every import's alias deferred.
func withImportsAllowed(allowed bool) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optImportsAllowed)
		c.disallowImports = !allowed
	}
}

// captureSources stores the load's source registry in *dst before the load reads anything, so a caller can
// render excerpts for a failed load. A nil dst captures nothing.
func captureSources(dst *Sources) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optCaptureSources)
		c.sourcesOut = dst
	}
}

// captureHostPaths stores in *dst, when the load starts, the map the load fills with the host path of each
// file-backed source. A nil dst captures nothing.
func captureHostPaths(dst *map[location.SourceID]string) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optCaptureHostPaths)
		c.hostPathsOut = dst
	}
}

// moduleRootFrom is [WithModuleRoot] for a root its caller found by moduleroot.Resolve, with the origin
// import diagnostics state. [Load] runs that ladder itself and refuses the option.
func moduleRootFrom(root, origin string) Option {
	return func(c *loadConfig) {
		WithModuleRoot(root)(c)
		c.given = append(c.given, optRootOrigin)
		c.moduleRootOrigin = origin
	}
}

// WithWarnings sets fn to receive every Warning, Info and Hint the load draws. fn is called as each is found,
// on the goroutine that called the load and before it returns. No such issue is ever in the load's error.
// Without the option, and with a nil fn, they are discarded.
func WithWarnings(fn func(diag.Issue)) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optWarnings)
		c.warnings = fn
	}
}

func (c *loadConfig) startCapture() {
	if c.sourcesOut == nil {
		return
	}
	if c.sourceRegistry == nil {
		c.sourceRegistry = source.NewRegistry()
	}
	*c.sourcesOut = newSources(c.sourceRegistry)
}
