package format

import "github.com/simon-lentz/yammm/internal/parse"

var (
	Preserves        = preserves
	LayoutViolations = layoutViolations
	Finalize         = finalizeFormattedText
)

func Collapsed(src string) (string, error) {
	ls, _, err := lexicalLines(src)
	if err != nil {
		return "", err
	}
	return joinLines(collapseBlankLines(ls)), nil
}

// Unchecked returns src after phases 1 to 5, without the postcondition, so a test can compare a rewrite the
// formatter would refuse.
func Unchecked(src string) (string, error) {
	src = lineEndingReplacer.Replace(src)
	ls, tokens, err := lexicalLines(src)
	if err != nil {
		return "", err
	}
	return reindentDocs(src, tokens, rewrite(ls)), nil
}

func preserves(in, out string) error {
	in = lineEndingReplacer.Replace(in)
	return preservesTokens(in, parse.Lex(in), out)
}

func WrapLongLines(text string) string {
	if text == "" {
		return ""
	}
	return joinLines(wrapLongLines(recordLines(text)))
}

func AlignColumns(text string) string {
	if text == "" {
		return ""
	}
	return joinLines(alignColumns(recordLines(text)))
}
