package mdsnippet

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

type Block struct {
	Tag     string
	Content string
	// File is the path the block was read from, as supplied to [Extract].
	File string
	// Line is the 1-based line of the opening fence.
	Line int
}

func (b Block) Ref() string {
	return fmt.Sprintf("%s:%d (```%s)", b.File, b.Line, b.Tag)
}

// Extract returns the fenced yammm blocks in source, as GitHub reads them, tagged with file for reporting.
func Extract(file, source string) []Block {
	var blocks []Block
	for _, b := range gfm.Parse([]byte(source)).FencedBlocks() {
		tag := b.Language()
		if _, extracted := extractedTags[tag]; extracted {
			blocks = append(blocks, Block{Tag: tag, Content: b.Text(), File: file, Line: b.Open + 1})
		}
	}
	return blocks
}

// ExtractFiles returns the yammm blocks of every path, in path order and then document order.
func ExtractFiles(paths ...string) ([]Block, error) {
	var blocks []Block
	for _, p := range paths {
		source, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", p, err)
		}
		blocks = append(blocks, Extract(p, string(source))...)
	}
	return blocks, nil
}

var diagnosticCode = regexp.MustCompile(`\b([EW]_[A-Z0-9_]+)\b`)

// DiagnosticCode returns the first diagnostic code that a comment of this block names, and whether one does.
func (b Block) DiagnosticCode() (string, bool) {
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
