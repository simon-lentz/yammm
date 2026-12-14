package snapshot

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/simon-lentz/yammm/diag"
)

// Option configures a call of this package. Each call's doc names the options
// it takes, and a call refuses any other with an error, with no diagnostic
// code, that names the option and the call.
type Option func(*config)

// optionKind names the constructor that built an [Option], so a call can refuse
// one it does not take.
type optionKind uint8

const (
	optIndent optionKind = iota
	optCreatedAt
	optMetadata
	optIssueLimit
	optRevalidation
	optIntegrityCheck
	optWarnings
)

var optionNames = [...]string{
	optIndent:         "WithIndent",
	optCreatedAt:      "WithCreatedAt",
	optMetadata:       "WithMetadata",
	optIssueLimit:     "WithIssueLimit",
	optRevalidation:   "WithRevalidation",
	optIntegrityCheck: "WithIntegrityCheck",
	optWarnings:       "WithWarnings",
}

type config struct {
	given []optionKind // every option passed, in argument order

	indent   string
	metadata map[string]string

	createdAt       time.Time
	createdAtMember json.RawMessage // createdAt's JSON text
	createdAtErr    error           // why createdAt has none

	skipIntegrityCheck bool

	// headerOnly marks the surfaces that read a header without trusting a
	// body. They accept an unrecognized hash algorithm, so dispatch can
	// classify a stale document by its header instead of receiving nil.
	headerOnly bool

	revalidate         bool
	revalidateSeverity diag.Severity

	issueLimit int

	// warnings receives each issue below failure severity a read draws; nil
	// discards them.
	warnings func(diag.Issue)
}

// defaultIssueLimit equals the cap schema.Load holds.
const defaultIssueLimit = 100

// newConfig applies opts to the state every call starts from. A surface that
// takes no option starts from it too, so its error holds at most
// defaultIssueLimit failures.
func newConfig(opts []Option) config {
	cfg := config{issueLimit: defaultIssueLimit}
	for _, o := range opts {
		o(&cfg)
	}
	return cfg
}

// refuse returns an error naming the first option call does not take, else the
// first whose value is outside its domain, or nil.
func (c *config) refuse(call string, takes ...optionKind) error {
	for _, g := range c.given {
		taken := false
		for _, t := range takes {
			taken = taken || g == t
		}
		if !taken {
			return fmt.Errorf("snapshot.%s does not take the %s option", call, optionNames[g])
		}
	}
	return c.refuseValue(call)
}

// refuseValue returns an error naming call and the first option whose value is
// outside its domain, or nil.
func (c *config) refuseValue(call string) error {
	for _, g := range c.given {
		switch {
		case g == optIssueLimit && c.issueLimit < 0:
			return fmt.Errorf("snapshot.%s: WithIssueLimit(%d): want 0 or more", call, c.issueLimit)
		case g == optRevalidation && (c.revalidateSeverity < diag.Fatal || c.revalidateSeverity > diag.Hint):
			return fmt.Errorf("snapshot.%s: WithRevalidation(%d): want a severity of diag.Fatal to diag.Hint", call, uint8(c.revalidateSeverity))
		case g == optIndent && strings.Trim(c.indent, " \t\n\r") != "":
			return fmt.Errorf("snapshot.%s: WithIndent(%s): want JSON white space: spaces, tabs, line feeds and carriage returns", call, diag.QuoteValue(c.indent))
		case g == optCreatedAt && c.createdAtErr != nil:
			return fmt.Errorf("snapshot.%s: WithCreatedAt(%s): want a time with an RFC 3339 form: %w", call, diag.QuoteValue(c.createdAt.String()), c.createdAtErr)
		case g == optMetadata:
			if err := invalidMetadata(c.metadata); err != nil {
				return fmt.Errorf("snapshot.%s: WithMetadata: %w", call, err)
			}
		}
	}
	return nil
}

// WithIndent sets the indentation of [Marshal]'s output: JSON white space, or
// "" for compact output, the default.
func WithIndent(indent string) Option {
	return func(c *config) {
		c.given = append(c.given, optIndent)
		c.indent = indent
	}
}

// WithCreatedAt sets the header's created_at, which [Marshal] writes in RFC
// 3339 in t's own offset and precision, and refuses a t that has no such form.
// A zero t writes none.
func WithCreatedAt(t time.Time) Option {
	return func(c *config) {
		c.given = append(c.given, optCreatedAt)
		c.createdAt = t
		c.createdAtMember, c.createdAtErr = createdAtMember(t)
	}
}

// WithMetadata sets the header's metadata, which [Marshal] refuses when a key
// or a value is not valid UTF-8. It copies m.
func WithMetadata(m map[string]string) Option {
	m = maps.Clone(m)
	return func(c *config) {
		c.given = append(c.given, optMetadata)
		c.metadata = m
	}
}

// WithIssueLimit sets how many failures the error of [Unmarshal] and [Verify]
// holds: 100 by default, 0 for no limit, and never negative. The most severe
// are kept and the rest counted, and the read does not stop early.
func WithIssueLimit(limit int) Option {
	return func(c *config) {
		c.given = append(c.given, optIssueLimit)
		c.issueLimit = limit
	}
}

// WithRevalidation makes [Unmarshal] and [Verify] run the validator over each
// root the structural checks left whole, and report what it finds at severity,
// one of [diag.Fatal] to [diag.Hint]. At Fatal or Error a finding refuses the
// document; below, it goes to [WithWarnings].
func WithRevalidation(severity diag.Severity) Option {
	return func(c *config) {
		c.given = append(c.given, optRevalidation)
		c.revalidate = true
		c.revalidateSeverity = severity
	}
}

// WithIntegrityCheck selects whether [Unmarshal], [Verify] and
// [UpdateMetadata] verify the integrity hash. With false, the hash is not
// checked; all other structural validation still runs and produces diagnostics
// with the standard snapshot codes. This follows etcd's SkipHashCheck pattern and
// supports debugging workflows where .ys files have been hand-edited for
// inspection; [UpdateMetadata] then seals under a new hash any body whose shape
// and text it accepts. With true — the default — a mismatch, or a header that
// holds no hash (an empty, null or absent integrity_hash), draws
// E_SNAPSHOT_INTEGRITY_MISMATCH.
func WithIntegrityCheck(check bool) Option {
	return func(c *config) {
		c.given = append(c.given, optIntegrityCheck)
		c.skipIntegrityCheck = !check
	}
}

// WithWarnings sets fn to receive every issue below failure severity that
// [Unmarshal] or [Verify] draws: a Warning, Info or Hint, which only
// [WithRevalidation] below failure severity produces. fn is called for each in
// the order found, a row's findings when its run ends, on the goroutine that
// made the call, never concurrently and before the call returns; no such issue
// is ever in the call's error, and none is capped. Without the option, and with
// a nil fn, such issues are discarded.
func WithWarnings(fn func(diag.Issue)) Option {
	return func(c *config) {
		c.given = append(c.given, optWarnings)
		c.warnings = fn
	}
}
