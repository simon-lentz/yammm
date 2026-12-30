package doclint

import (
	"fmt"
	"os"
	"regexp"

	"github.com/simon-lentz/yammm/internal/gfm"
	"github.com/simon-lentz/yammm/internal/parse"
)

// The genres of example. The package documentation states the gate of each.
const (
	TagYammm   = "yammm"
	TagSnippet = "yammm-snippet"
	TagSchema  = "yammm-schema"
	TagInvalid = "yammm-invalid"
)

var extractedTags = map[string]struct{}{
	TagYammm:   {},
	TagSnippet: {},
	TagSchema:  {},
	TagInvalid: {},
}

type Example struct {
	Tag     string
	Content string
	// File is the path the block was read from, as supplied to [ExtractExamples].
	File string
	// Line is the 1-based line of the opening fence.
	Line int
}

func (b Example) Ref() string {
	return fmt.Sprintf("%s:%d (```%s)", b.File, b.Line, b.Tag)
}

// ExtractExamples returns the fenced yammm blocks in source, as GitHub reads them, tagged with file for
// reporting.
func ExtractExamples(file, source string) []Example {
	var blocks []Example
	for _, b := range gfm.Parse([]byte(source)).FencedBlocks() {
		tag := b.Language()
		if _, extracted := extractedTags[tag]; extracted {
			blocks = append(blocks, Example{Tag: tag, Content: b.Text(), File: file, Line: b.Open + 1})
		}
	}
	return blocks
}

// ReadExamples returns the yammm blocks of every path, in path order and then document order.
func ReadExamples(paths ...string) ([]Example, error) {
	var blocks []Example
	for _, p := range paths {
		source, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", p, err)
		}
		blocks = append(blocks, ExtractExamples(p, string(source))...)
	}
	return blocks, nil
}

var diagnosticCode = regexp.MustCompile(`\b([EW]_[A-Z0-9_]+)\b`)

// DiagnosticCode returns the first diagnostic code that a comment of this block names, and whether one does.
func (b Example) DiagnosticCode() (string, bool) {
	for _, t := range parse.Lex(b.Content) {
		if t.Kind != "SL_COMMENT" && t.Kind != "DOC_COMMENT" {
			continue
		}
		if m := diagnosticCode.FindStringSubmatch(t.Value); m != nil {
			return m[1], true
		}
	}
	return "", false
}
