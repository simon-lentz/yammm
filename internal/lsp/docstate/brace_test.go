package docstate

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBraceScanner_ScanLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		line           string
		maxCol         int
		initialDepth   int
		initialComment bool
		wantDepth      int
		wantComment    bool
	}{
		{"empty line", "", 0, 0, false, 0, false},
		{"open brace", "type Foo {", 10, 0, false, 1, false},
		{"close brace", "}", 1, 1, false, 0, false},
		{"brace in string", `name "hello { world"`, 20, 0, false, 0, false},
		{"line comment hides brace", "// {", 4, 0, false, 0, false},
		{"block comment start", "/* { */", 7, 0, false, 0, false},
		{"block comment continuation", "still in comment */", 19, 0, true, 0, false},
		{"nested braces", "{ { } }", 7, 0, false, 0, false},
		{"maxCol truncation", "{ }", 2, 0, false, 1, false},
		{"brace in single-quoted string", "'{'", 3, 0, false, 0, false},
		{"escaped quote in string", `"hello \" {"`, 12, 0, false, 0, false},
		{"url in string no false comment", `name "http://example"`, 21, 0, false, 0, false},
		// A brace in a regex is pattern syntax. Counting one shifts the depth of every later line.
		{"unbalanced brace in regex", `! "bad" p =~ /^\{/`, 18, 0, false, 0, false},
		{"repetition count in regex", `! "bad" p =~ /^[a-z]{3}$/`, 25, 0, false, 0, false},
		// A lone slash is division.
		{"lone division slash then brace", "a / b {", 7, 0, false, 1, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			bs := BraceScanner{Depth: tt.initialDepth, InBlockComment: tt.initialComment}
			depth := bs.ScanLine(tt.line, tt.maxCol)
			assert.Equal(t, tt.wantDepth, depth, "depth")
			assert.Equal(t, tt.wantComment, bs.InBlockComment, "inBlockComment")
		})
	}
}

func TestComputeBraceDepths(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		text        string
		wantDepths  []int
		wantComment []bool
	}{
		{
			name:        "simple type",
			text:        "type Foo {\n\tname String\n}",
			wantDepths:  []int{1, 1, 0},
			wantComment: []bool{false, false, false},
		},
		{
			name:        "multiline block comment",
			text:        "/* start\nstill comment\n*/ type Foo {",
			wantDepths:  []int{0, 0, 1},
			wantComment: []bool{true, true, false},
		},
		{
			name:        "CRLF normalized",
			text:        "type Foo {\r\n}",
			wantDepths:  []int{1, 0},
			wantComment: []bool{false, false},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			depths, inComment := ComputeBraceDepths(tt.text)
			assert.Equal(t, tt.wantDepths, depths, "depths")
			assert.Equal(t, tt.wantComment, inComment, "inComment")
		})
	}
}

func TestInStringOrComment(t *testing.T) {
	t.Parallel()

	// pos is the index of the '@'.
	tests := []struct {
		name       string
		line       string
		startBlock bool
		want       bool
	}{
		{"bare annotation", "\tstate String @index", false, false},
		{"inside double-quoted string", `email Pattern["user@index.com"]`, false, true},
		{"inside single-quoted string", `x Pattern[' @tag']`, false, true},
		{"inside same-line block comment", "/* see @vector */", false, true},
		{"inside line comment", "// see @index here", false, true},
		{"continued block comment", "@vector still commented */", true, true},
		{"after closed block comment", "/* c */ state @index", false, false},
		{"after closed string", `x Pattern["y"] @index`, false, false},
		// An email pattern in an invariant holds an '@'.
		{"inside regex literal", `! "bad" email =~ /^[a-z]+@example[.]com$/`, false, true},
		{"inside regex naming an annotation", "! \"bad\" tag =~ /^@index$/", false, true},
		{"after closed regex", "! \"bad\" tag =~ /^x$/ @index", false, false},
		// A slash with no partner on the line is division.
		{"after lone division slash", "! \"r\" a / b @index", false, false},
		{"escaped slash does not close the literal", `! "bad" p =~ /a\/b@c/`, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pos := -1
			for i := range len(tt.line) {
				if tt.line[i] == '@' {
					pos = i
					break
				}
			}
			if pos < 0 {
				t.Fatalf("test line %q has no '@'", tt.line)
			}
			assert.Equal(t, tt.want, InStringOrComment(tt.line, pos, tt.startBlock))
		})
	}
}

func TestLineStartsInBlockComment(t *testing.T) {
	t.Parallel()

	text := "schema \"m\"\n/* opened here\n   still inside\n*/ closed\ncode"
	depths, inComment := ComputeBraceDepths(text)
	doc := &Snapshot{
		Text:      text,
		Version:   3,
		LineState: &LineState{Version: 3, BraceDepth: depths, InBlockComment: inComment},
	}

	tests := []struct {
		line int
		want bool
	}{
		{0, false},
		{1, false}, // the line that opens the comment
		{2, true},
		{3, true}, // the line that closes it
		{4, false},
	}
	for _, tt := range tests {
		if got := doc.LineStartsInBlockComment(tt.line); got != tt.want {
			t.Errorf("line %d: got %v, want %v", tt.line, got, tt.want)
		}
	}

	if (&Snapshot{Text: text, Version: 3}).LineStartsInBlockComment(2) {
		t.Error("a snapshot without line state should answer false")
	}
	stale := &Snapshot{Text: text, Version: 4, LineState: &LineState{Version: 3, InBlockComment: inComment}}
	if stale.LineStartsInBlockComment(2) {
		t.Error("line state from an older document version must not be trusted")
	}
}
