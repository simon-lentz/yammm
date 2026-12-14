package docstate

import "strings"

// BraceScanner tracks brace nesting depth across lines, skipping braces inside comments, string literals and
// regex literals.
type BraceScanner struct {
	Depth          int
	InBlockComment bool
}

// regexpEnd returns the index one past the closing '/' of the regex literal that begins at line[start], and
// whether it closes on this line. The caller must already have ruled out "//" and "/*", which win in the
// lexer.
func regexpEnd(line string, start int) (int, bool) {
	for i := start + 1; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '/':
			return i + 1, true
		}
	}
	return 0, false
}

// ScanLine scans the line's first maxCol bytes and returns the depth after them. It reads one byte past
// maxCol to see a two-character comment delimiter that starts before it.
func (bs *BraceScanner) ScanLine(line string, maxCol int) int {
	if maxCol > len(line) {
		maxCol = len(line)
	}

	j := 0
	for j < maxCol {
		if bs.InBlockComment {
			if j+1 < len(line) && line[j] == '*' && line[j+1] == '/' {
				j += 2
				bs.InBlockComment = false
				continue
			}
			j++
			continue
		}

		ch := line[j]

		if j+1 < len(line) && line[j] == '/' && line[j+1] == '/' {
			break
		}

		if j+1 < len(line) && line[j] == '/' && line[j+1] == '*' {
			bs.InBlockComment = true
			j += 2
			continue
		}

		// An end past maxCol is right: every byte up to maxCol is in the literal.
		if ch == '/' {
			if end, ok := regexpEnd(line, j); ok {
				j = end
				continue
			}
		}

		if ch == '"' || ch == '\'' {
			quote := ch
			j++
			for j < maxCol {
				if line[j] == '\\' && j+1 < maxCol {
					j += 2
					continue
				}
				if line[j] == quote {
					j++
					break
				}
				j++
			}
			continue
		}

		switch ch {
		case '{':
			bs.Depth++
		case '}':
			bs.Depth--
		}
		j++
	}

	return bs.Depth
}

// InStringOrComment reports whether the byte at pos is inside a string literal, a regex literal or a comment.
// startInBlockComment is the block-comment state at the start of the line. The answer is for a content byte
// such as '@': a pos on a quote or a comment delimiter is not handled.
func InStringOrComment(line string, pos int, startInBlockComment bool) bool {
	inBlock := startInBlockComment
	for i := 0; i < len(line); i++ {
		if i == pos {
			return inBlock
		}
		switch {
		case inBlock:
			if line[i] == '*' && i+1 < len(line) && line[i+1] == '/' {
				inBlock = false
				i++
			}
		case line[i] == '/' && i+1 < len(line) && line[i+1] == '/':
			return pos > i
		case line[i] == '/' && i+1 < len(line) && line[i+1] == '*':
			inBlock = true
			i++
		case line[i] == '/':
			end, ok := regexpEnd(line, i)
			if !ok {
				break // division
			}
			if pos > i && pos < end {
				return true
			}
			i = end - 1 // the loop's i++ moves past the literal
		case line[i] == '"' || line[i] == '\'':
			quote := line[i]
			for i++; i < len(line); i++ {
				if i == pos {
					return true
				}
				if line[i] == '\\' && i+1 < len(line) {
					i++
					if i == pos {
						return true
					}
					continue
				}
				if line[i] == quote {
					break
				}
			}
		}
	}
	return inBlock
}

// ComputeBraceDepths returns, for each line of text, the brace depth at its end and whether it ends inside a
// block comment. Line endings are normalized first.
func ComputeBraceDepths(text string) (depths []int, inComment []bool) {
	text = NormalizeLineEndings(text)
	lines := strings.Split(text, "\n")
	depths = make([]int, len(lines))
	inComment = make([]bool, len(lines))

	var bs BraceScanner
	for i, line := range lines {
		bs.ScanLine(line, len(line))
		depths[i] = bs.Depth
		inComment[i] = bs.InBlockComment
	}

	return depths, inComment
}
