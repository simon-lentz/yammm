package schema

import (
	"fmt"
	"maps"
	"slices"

	"github.com/simon-lentz/yammm/diagnostic"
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
	optOverlay
	optSourcesTo
	optWarnings
)

var optionNames = [...]string{
	optModuleRoot:    "WithModuleRoot",
	optSourcesOnly:   "WithSourcesOnly",
	optSyntheticRoot: "WithSyntheticRoot",
	optOverlay:       "WithOverlay",
	optSourcesTo:     "WithSourcesTo",
	optWarnings:      "WithWarnings",
}

type loadConfig struct {
	given         []optionKind // every option passed, in argument order
	moduleRoot    string
	syntheticRoot string
	sourcesOnly   bool
	overlay       map[string][]byte
	sourcesTo     *Sources
	warnings      func(diagnostic.Issue)
	// syntheticRootSet tells an empty root, which is an error, from no option.
	syntheticRootSet bool

	sources Sources // the load's own, which *sourcesTo holds too
}

// loadIssueLimit is the most failures one load collects. A Fatal that ends the load joins them past it.
const loadIssueLimit = 100

// newLoadConfig applies opts and stores the load's sources where [WithSourcesTo] asks, so a load that is then
// refused has them too.
func newLoadConfig(opts []Option) *loadConfig {
	cfg := &loadConfig{sources: newSources()}
	for _, opt := range opts {
		opt(cfg)
	}
	if cfg.sourcesTo != nil {
		*cfg.sourcesTo = cfg.sources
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
// boundary and where a relative key of [LoadSourcesWithEntry] resolves. An empty root sets none, and any other
// reads no yammm.mod marker. [LoadString] refuses the option, and so does a load given [WithSyntheticRoot].
// [Load] refuses a root it cannot open with a Fatal E_LOAD_IO_FAILURE, and [LoadSourcesWithEntry] one that is
// a file or lies under one, or that is on disk and cannot be opened for an import.
func WithModuleRoot(root string) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optModuleRoot)
		c.moduleRoot = root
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

// WithOverlay gives [Load] sources that stand in for the files at their paths, such as an editor's unsaved
// documents. A key resolves as Load's path does and may name no file on disk, and the entry can be one of them.
// Two keys that name one source are refused. [LoadString] and [LoadSourcesWithEntry] refuse the option.
func WithOverlay(files map[string][]byte) Option {
	files = maps.Clone(files)
	return func(c *loadConfig) {
		c.given = append(c.given, optOverlay)
		c.overlay = files
	}
}

// WithSourcesTo stores the load's [Sources] in *dst before the load reads anything, so a caller has them for a
// load that fails. They are complete when the load returns. A nil dst stores nothing.
func WithSourcesTo(dst *Sources) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optSourcesTo)
		c.sourcesTo = dst
	}
}

// WithWarnings sets fn to receive every Warning, Info and Hint the load draws. fn is called as each is found,
// on the goroutine that called the load and before it returns. No such issue is ever in the load's error.
// Without the option, and with a nil fn, they are discarded.
func WithWarnings(fn func(diagnostic.Issue)) Option {
	return func(c *loadConfig) {
		c.given = append(c.given, optWarnings)
		c.warnings = fn
	}
}
