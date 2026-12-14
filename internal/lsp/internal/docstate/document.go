package docstate

// LineState caches the per-line scan of one document version.
type LineState struct {
	Version        int
	BraceDepth     []int  // depth at the end of line i
	InBlockComment []bool // whether line i ends inside a block comment
}

// Document is an open document in the workspace. It holds no identity: each analysis resolves its URI again,
// so a link retargeted since the document opened is analysed as the file it names now.
type Document struct {
	URI       string
	Version   int
	Text      string
	OpenOrder int

	LineState *LineState
}

// Snapshot is a point-in-time view of a document. Callers must not modify what it points at.
type Snapshot struct {
	URI       string
	Version   int
	Text      string
	LineState *LineState // may be nil
}

// LineStartsInBlockComment reports whether the given 0-based line begins inside a block comment. It returns
// false for a nil snapshot and when LineState is absent or for another version.
func (s *Snapshot) LineStartsInBlockComment(line int) bool {
	if s == nil || s.LineState == nil || s.LineState.Version != s.Version {
		return false
	}
	prev := line - 1
	if prev < 0 || prev >= len(s.LineState.InBlockComment) {
		return false
	}
	return s.LineState.InBlockComment[prev]
}
