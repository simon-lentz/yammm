package snapshot

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/simon-lentz/yammm/diagnostic"
)

// Option configures a call of this package. Each call's doc names the options it takes, and a call refuses
// any other.
type Option func(*config)

// optionKind names the constructor that built an [Option], so a call can refuse one it does not take.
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

	// headerOnly marks a read of the header alone. It accepts an unrecognized hash algorithm, so a caller can
	// classify a stale document.
	headerOnly bool

	revalidate         bool
	revalidateSeverity diagnostic.Severity

	issueLimit int

	// nil discards them
	warnings func(diagnostic.Issue)
}

const defaultIssueLimit = 100

func newConfig(opts []Option) config {
	cfg := config{issueLimit: defaultIssueLimit}
	for _, o := range opts {
		o(&cfg)
	}
	return cfg
}

// refuse returns an error naming the first option call does not take, else the first whose value is outside
// its domain.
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

func (c *config) refuseValue(call string) error {
	for _, g := range c.given {
		switch {
		case g == optIssueLimit && c.issueLimit < 0:
			return fmt.Errorf("snapshot.%s: WithIssueLimit(%d): want 0 or more", call, c.issueLimit)
		case g == optRevalidation && (c.revalidateSeverity < diagnostic.Fatal || c.revalidateSeverity > diagnostic.Hint):
			return fmt.Errorf("snapshot.%s: WithRevalidation(%d): want a severity of diagnostic.Fatal to diagnostic.Hint", call, uint8(c.revalidateSeverity))
		case g == optIndent && strings.Trim(c.indent, " \t\n\r") != "":
			return fmt.Errorf("snapshot.%s: WithIndent(%s): want JSON white space: spaces, tabs, line feeds and carriage returns", call, diagnostic.QuoteValue(c.indent))
		case g == optCreatedAt && c.createdAtErr != nil:
			return fmt.Errorf("snapshot.%s: WithCreatedAt(%s): want a time with an RFC 3339 form: %w", call, diagnostic.QuoteValue(c.createdAt.String()), c.createdAtErr)
		case g == optMetadata:
			if err := invalidMetadata(c.metadata); err != nil {
				return fmt.Errorf("snapshot.%s: WithMetadata: %w", call, err)
			}
		}
	}
	return nil
}

// WithIndent sets the indentation of [Marshal]'s output: JSON white space, or "" for compact output, the
// default.
func WithIndent(indent string) Option {
	return func(c *config) {
		c.given = append(c.given, optIndent)
		c.indent = indent
	}
}

// WithCreatedAt sets the header's created_at, which [Marshal] writes in RFC 3339 in t's own offset and
// precision. Marshal refuses a t that has no such form, and writes none for a zero t.
func WithCreatedAt(t time.Time) Option {
	return func(c *config) {
		c.given = append(c.given, optCreatedAt)
		c.createdAt = t
		c.createdAtMember, c.createdAtErr = createdAtMember(t)
	}
}

// WithMetadata sets the header's metadata. It copies m, and [Marshal] refuses a key or a value that is not
// valid UTF-8.
func WithMetadata(m map[string]string) Option {
	m = maps.Clone(m)
	return func(c *config) {
		c.given = append(c.given, optMetadata)
		c.metadata = m
	}
}

// WithIssueLimit sets how many failures the error of [Unmarshal] and [Verify] holds: 100 by default, 0 for no
// limit, and never negative. The most severe are kept and the rest counted, and the read does not stop early.
func WithIssueLimit(limit int) Option {
	return func(c *config) {
		c.given = append(c.given, optIssueLimit)
		c.issueLimit = limit
	}
}

// WithRevalidation makes [Unmarshal] and [Verify] run the validator over each root the structural checks left
// whole, and report what it finds at severity, one of [diagnostic.Fatal] to [diagnostic.Hint]. At Fatal or
// Error a finding refuses the document. Below Error it goes to [WithWarnings]. A finding stands at the root's
// stored provenance.
func WithRevalidation(severity diagnostic.Severity) Option {
	return func(c *config) {
		c.given = append(c.given, optRevalidation)
		c.revalidate = true
		c.revalidateSeverity = severity
	}
}

// WithIntegrityCheck selects whether [Unmarshal], [Verify] and [UpdateMetadata] verify the integrity hash, as
// they do by default. A mismatch, or a header that holds no hash, draws E_SNAPSHOT_INTEGRITY_MISMATCH. With
// false every other check still runs, and [UpdateMetadata] seals a body it did not verify under a new hash.
func WithIntegrityCheck(check bool) Option {
	return func(c *config) {
		c.given = append(c.given, optIntegrityCheck)
		c.skipIntegrityCheck = !check
	}
}

// WithWarnings sets fn to receive each issue below failure severity that [Unmarshal] or [Verify] draws, which
// only [WithRevalidation] produces. fn runs on the caller's goroutine, in the order found, before the call
// returns. No limit caps these issues, and a nil fn discards them.
func WithWarnings(fn func(diagnostic.Issue)) Option {
	return func(c *config) {
		c.given = append(c.given, optWarnings)
		c.warnings = fn
	}
}
