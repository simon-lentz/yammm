package source

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func TestNewRegistry(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	if reg == nil {
		t.Fatal("NewRegistry() returned nil")
	}
	if got := len(reg.Keys()); got != 0 {
		t.Errorf("NewRegistry() holds %d sources; want 0", got)
	}
}

func TestRegistry_Register_And_ContentBySource(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	content := []byte("type Person {\n  name: string\n}\n")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	got, ok := reg.ContentBySource(sourceID)
	if !ok {
		t.Fatal("ContentBySource() returned false for registered source")
	}
	if string(got) != string(content) {
		t.Errorf("ContentBySource() = %q; want %q", got, content)
	}
}

func TestRegistry_ContentBySource_UnknownSource(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://unknown.yammm"))

	_, ok := reg.ContentBySource(sourceID)
	if ok {
		t.Error("ContentBySource() returned true for unknown source")
	}
}

func TestRegistry_Content_Span(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	content := []byte("type Person {}")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	span := location.Span{Source: sourceID, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 1}}
	got, ok := reg.Content(span)
	if !ok {
		t.Fatal("Content(span) returned false for registered source")
	}
	if string(got) != string(content) {
		t.Errorf("Content(span) = %q; want %q", got, content)
	}
}

func TestRegistry_Register_IdempotentSameContent(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	content := []byte("type Person {}")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("First Register() error: %v", err)
	}

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Second Register() with same content error: %v", err)
	}

	if got := len(reg.Keys()); got != 1 {
		t.Errorf("registry holds %d sources; want 1 after idempotent registration", got)
	}
}

func TestRegistry_Register_CollisionDifferentContent(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	content1 := []byte("type Person {}")
	content2 := []byte("type Vehicle {}")

	if err := reg.Register(sourceID, content1); err != nil {
		t.Fatalf("First Register() error: %v", err)
	}

	err := reg.Register(sourceID, content2)
	if err == nil {
		t.Fatal("Register() with different content should return error")
	}

	collisionErr, ok := errors.AsType[*KeyCollisionError](err)
	if !ok {
		t.Errorf("Register() error = %T; want *KeyCollisionError", err)
	}
	if collisionErr.SourceID != sourceID {
		t.Errorf("KeyCollisionError.SourceID = %v; want %v", collisionErr.SourceID, sourceID)
	}
}

func TestRegistry_Register_DefensiveCopy(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	content := []byte("original content")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	content[0] = 'X'

	got, ok := reg.ContentBySource(sourceID)
	if !ok {
		t.Fatal("ContentBySource() returned false")
	}
	if got[0] == 'X' {
		t.Error("Registry did not make defensive copy; mutation propagated")
	}
	if string(got) != "original content" {
		t.Errorf("ContentBySource() = %q; want %q", got, "original content")
	}
}

func TestRegistry_ContentBySource_DefensiveCopy(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	content := []byte("original content")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	got1, ok := reg.ContentBySource(sourceID)
	if !ok {
		t.Fatal("ContentBySource() returned false")
	}
	got1[0] = 'X'

	got2, ok := reg.ContentBySource(sourceID)
	if !ok {
		t.Fatal("ContentBySource() returned false on second call")
	}
	if got2[0] == 'X' {
		t.Error("ContentBySource() did not return defensive copy; mutation propagated to registry")
	}
	if string(got2) != "original content" {
		t.Errorf("ContentBySource() = %q; want %q", got2, "original content")
	}
}

func TestRegistry_PositionAt_SimpleASCII(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	// The newlines are bytes 5, 11 and 13.
	content := []byte("hello\nworld\n!\n")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		name       string
		byteOffset int
		wantLine   int
		wantColumn int
		wantByte   int
		wantZero   bool
	}{
		{"start of file", 0, 1, 1, 0, false},
		{"middle of line 1", 2, 1, 3, 2, false},
		{"end of line 1 content", 4, 1, 5, 4, false},
		{"newline of line 1", 5, 1, 6, 5, false},
		{"start of line 2", 6, 2, 1, 6, false},
		{"middle of line 2", 8, 2, 3, 8, false},
		{"start of line 3", 12, 3, 1, 12, false},
		{"EOF position", 14, 4, 1, 14, false},
		{"negative offset", -1, 0, 0, 0, true},
		{"beyond EOF", 15, 0, 0, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pos := reg.PositionAt(sourceID, tt.byteOffset)
			if pos.IsValid() == tt.wantZero {
				t.Errorf("PositionAt(%d).IsValid() = %v; want %v", tt.byteOffset, pos.IsValid(), !tt.wantZero)
				return
			}
			if tt.wantZero {
				return
			}
			if pos.Line != tt.wantLine {
				t.Errorf("PositionAt(%d).Line = %d; want %d", tt.byteOffset, pos.Line, tt.wantLine)
			}
			if pos.Column != tt.wantColumn {
				t.Errorf("PositionAt(%d).Column = %d; want %d", tt.byteOffset, pos.Column, tt.wantColumn)
			}
			if pos.Offset != tt.wantByte {
				t.Errorf("PositionAt(%d).Offset = %d; want %d", tt.byteOffset, pos.Offset, tt.wantByte)
			}
		})
	}
}

func TestRegistry_PositionAt_CRLF(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://crlf.yammm"))
	// The CR LF pairs are bytes 2-3 and 6-7.
	content := []byte("ab\r\ncd\r\ne")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		name       string
		byteOffset int
		wantLine   int
		wantColumn int
	}{
		{"start of file", 0, 1, 1},
		{"after 'a'", 1, 1, 2},
		{"on CR of line 1", 2, 1, 3},
		{"on LF of line 1", 3, 1, 4},
		{"start of line 2", 4, 2, 1},
		{"on CR of line 2", 6, 2, 3},
		{"start of line 3", 8, 3, 1},
		{"EOF", 9, 3, 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pos := reg.PositionAt(sourceID, tt.byteOffset)
			if !pos.IsValid() {
				t.Fatalf("PositionAt(%d) returned zero Position", tt.byteOffset)
			}
			if pos.Line != tt.wantLine {
				t.Errorf("PositionAt(%d).Line = %d; want %d", tt.byteOffset, pos.Line, tt.wantLine)
			}
			if pos.Column != tt.wantColumn {
				t.Errorf("PositionAt(%d).Column = %d; want %d", tt.byteOffset, pos.Column, tt.wantColumn)
			}
		})
	}
}

func TestRegistry_PositionAt_UTF8(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://utf8.yammm"))
	// Line 1 is bytes 0-5 with é two bytes, and each rune of line 2 is three bytes.
	content := []byte("café\n日本語")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		name       string
		byteOffset int
		wantLine   int
		wantColumn int
	}{
		{"start", 0, 1, 1},
		{"after 'c'", 1, 1, 2},
		{"after 'a'", 2, 1, 3},
		{"after 'f'", 3, 1, 4},
		{"at newline", 5, 1, 5},           // byte 5 is newline character (5th char on line)
		{"start of line 2", 6, 2, 1},      // after newline
		{"after '日' (3 bytes)", 9, 2, 2},  // bytes 6-8 are first char
		{"after '本' (3 bytes)", 12, 2, 3}, // bytes 9-11 are second char
		{"EOF", 15, 2, 4},                 // after all 3 kanji
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pos := reg.PositionAt(sourceID, tt.byteOffset)
			if !pos.IsValid() {
				t.Fatalf("PositionAt(%d) returned zero Position", tt.byteOffset)
			}
			if pos.Line != tt.wantLine {
				t.Errorf("PositionAt(%d).Line = %d; want %d", tt.byteOffset, pos.Line, tt.wantLine)
			}
			if pos.Column != tt.wantColumn {
				t.Errorf("PositionAt(%d).Column = %d; want %d", tt.byteOffset, pos.Column, tt.wantColumn)
			}
		})
	}
}

func TestRegistry_PositionAt_UnknownSource(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://unknown.yammm"))

	pos := reg.PositionAt(sourceID, 0)
	if pos.IsValid() {
		t.Error("PositionAt() returned non-zero Position for unknown source")
	}
}

func TestRegistry_LineStartByte(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	content := []byte("hello\nworld\n!")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		line     int
		wantByte int
		wantOK   bool
	}{
		{1, 0, true},
		{2, 6, true},
		{3, 12, true},
		{0, 0, false},
		{4, 0, false},
		{-1, 0, false},
	}

	for _, tt := range tests {
		byteOff, ok := reg.LineStartByte(sourceID, tt.line)
		if ok != tt.wantOK {
			t.Errorf("LineStartByte(line=%d) ok = %v; want %v", tt.line, ok, tt.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if byteOff != tt.wantByte {
			t.Errorf("LineStartByte(line=%d) = %d; want %d", tt.line, byteOff, tt.wantByte)
		}
	}
}

func TestRegistry_LineStartByte_UnknownSource(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://unknown.yammm"))

	_, ok := reg.LineStartByte(sourceID, 1)
	if ok {
		t.Error("LineStartByte() returned ok=true for unknown source")
	}
}

func TestRegistry_EmptyContent(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://empty.yammm"))
	content := []byte{}

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	got, ok := reg.ContentBySource(sourceID)
	if !ok {
		t.Fatal("ContentBySource() returned false for registered empty source")
	}
	if len(got) != 0 {
		t.Errorf("ContentBySource() len = %d; want 0", len(got))
	}

	pos := reg.PositionAt(sourceID, 0)
	if !pos.IsValid() {
		t.Fatal("PositionAt(0) returned zero Position for empty content")
	}
	if pos.Line != 1 || pos.Column != 1 {
		t.Errorf("PositionAt(0) = (line=%d, col=%d); want (1, 1)", pos.Line, pos.Column)
	}
}

func TestRegistry_SingleLineNoNewline(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://single.yammm"))
	content := []byte("hello")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		byteOffset int
		wantLine   int
		wantColumn int
	}{
		{0, 1, 1},
		{2, 1, 3},
		{5, 1, 6}, // EOF
	}

	for _, tt := range tests {
		pos := reg.PositionAt(sourceID, tt.byteOffset)
		if !pos.IsValid() {
			t.Fatalf("PositionAt(%d) returned zero Position", tt.byteOffset)
		}
		if pos.Line != tt.wantLine || pos.Column != tt.wantColumn {
			t.Errorf("PositionAt(%d) = (line=%d, col=%d); want (%d, %d)",
				tt.byteOffset, pos.Line, pos.Column, tt.wantLine, tt.wantColumn)
		}
	}
}

func TestRegistry_Keys(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()

	sources := []string{"test://c.yammm", "test://a.yammm", "test://b.yammm"}
	for _, s := range sources {
		sourceID := yammmtest.Must(location.NewSourceID(s))
		if err := reg.Register(sourceID, []byte("content")); err != nil {
			t.Fatalf("Register() error: %v", err)
		}
	}

	keys := reg.Keys()
	if len(keys) != 3 {
		t.Fatalf("Keys() len = %d; want 3", len(keys))
	}

	want := []string{"test://a.yammm", "test://b.yammm", "test://c.yammm"}
	for i, k := range keys {
		if k.String() != want[i] {
			t.Errorf("Keys()[%d] = %q; want %q", i, k.String(), want[i])
		}
	}

	keys[0] = yammmtest.Must(location.NewSourceID("test://modified.yammm"))
	keysAgain := reg.Keys()
	if keysAgain[0].String() == "test://modified.yammm" {
		t.Error("Keys() did not return defensive copy; modification propagated")
	}
}

func TestRegistry_Has(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	otherID := yammmtest.Must(location.NewSourceID("test://other.yammm"))

	if reg.Has(sourceID) {
		t.Error("Has() returned true before registration")
	}

	if err := reg.Register(sourceID, []byte("content")); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	if !reg.Has(sourceID) {
		t.Error("Has() returned false after registration")
	}
	if reg.Has(otherID) {
		t.Error("Has() returned true for unregistered source")
	}
}

func TestRegistry_KeysCountsEachRegistration(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()

	if got := len(reg.Keys()); got != 0 {
		t.Errorf("empty registry holds %d sources; want 0", got)
	}

	for i := range 5 {
		sourceID := yammmtest.Must(location.NewSourceID("test://source" + string(rune('0'+i)) + ".yammm"))
		if err := reg.Register(sourceID, []byte("content")); err != nil {
			t.Fatalf("Register() error: %v", err)
		}
	}

	if got := len(reg.Keys()); got != 5 {
		t.Errorf("registry holds %d sources; want 5", got)
	}
}

func TestProvenanceUTF8ByteOffsets(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://utf8_test.yammm"))

	// Bytes: "type " 0-4, 日 5-7, 本 8-10, 語 11-13, " { name: caf" 14-25, é 26-27, " " 28, 🎉 29-32, " }\n"
	// 33-35.
	content := []byte("type 日本語 { name: café 🎉 }\n")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		name        string
		byteOffset  int
		wantLine    int
		wantColumn  int
		description string
	}{
		{
			name:        "start of file",
			byteOffset:  0,
			wantLine:    1,
			wantColumn:  1,
			description: "position at 't' in 'type'",
		},
		{
			name:        "start of CJK",
			byteOffset:  5,
			wantLine:    1,
			wantColumn:  6,
			description: "position at '日' (after 'type ')",
		},
		{
			name:        "second CJK char",
			byteOffset:  8,
			wantLine:    1,
			wantColumn:  7,
			description: "position at '本' (after 'type 日')",
		},
		{
			name:        "third CJK char",
			byteOffset:  11,
			wantLine:    1,
			wantColumn:  8,
			description: "position at '語' (after 'type 日本')",
		},
		{
			name:        "after CJK before brace",
			byteOffset:  14,
			wantLine:    1,
			wantColumn:  9,
			description: "position at ' ' after '語'",
		},
		{
			name:        "at latin extended char",
			byteOffset:  26,
			wantLine:    1,
			wantColumn:  21,
			description: "position at 'é' in 'café'",
		},
		{
			name:        "at emoji",
			byteOffset:  29,
			wantLine:    1,
			wantColumn:  23,
			description: "position at '🎉'",
		},
		{
			name:        "after emoji",
			byteOffset:  33,
			wantLine:    1,
			wantColumn:  24,
			description: "position at ' ' after emoji",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pos := reg.PositionAt(sourceID, tt.byteOffset)
			if !pos.IsValid() {
				t.Fatalf("PositionAt(%d) returned zero Position", tt.byteOffset)
			}
			if pos.Line != tt.wantLine {
				t.Errorf("PositionAt(%d).Line = %d; want %d (%s)",
					tt.byteOffset, pos.Line, tt.wantLine, tt.description)
			}
			if pos.Column != tt.wantColumn {
				t.Errorf("PositionAt(%d).Column = %d; want %d (%s)",
					tt.byteOffset, pos.Column, tt.wantColumn, tt.description)
			}
		})
	}
}

func TestProvenanceUTF8Roundtrip(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://roundtrip_test.yammm"))

	content := []byte("aé中🔥\n")
	// a=0, é=1-2, 中=3-5, 🔥=6-9, \n=10
	validBoundaries := []int{0, 1, 3, 6, 10, 11}

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	for _, byteOffset := range validBoundaries {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			pos := reg.PositionAt(sourceID, byteOffset)
			if !pos.IsValid() {
				t.Fatalf("PositionAt(%d) returned zero Position", byteOffset)
			}

			if pos.Offset != byteOffset {
				t.Errorf("PositionAt(%d).Offset = %d; want %d",
					byteOffset, pos.Offset, byteOffset)
			}
		})
	}
}

func TestProvenanceUTF8MultiLineWithCJK(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://multiline_cjk.yammm"))

	// Line 1 is bytes 0-18, line 2 is 19-29, line 3 is 30-46 and line 4 is 47-48.
	content := []byte("schema \"日本語\"\ntype 人 {\n  名前: String\n}\n")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		name       string
		byteOffset int
		wantLine   int
		wantColumn int
	}{
		{"start of line 1", 0, 1, 1},
		{"start of CJK in line 1", 8, 1, 9}, // after 'schema "' (8 chars)
		{"start of line 2", 19, 2, 1},       // byte after '\n' at 18
		{"CJK type name", 24, 2, 6},         // '人' after 'type ' (5 chars)
		{"start of line 3", 30, 3, 1},       // byte after '\n' at 29
		{"CJK property name", 32, 3, 3},     // '名' after '  ' (2 chars)
		{"start of line 4", 47, 4, 1},       // byte after '\n' at 46
		{"closing brace", 47, 4, 1},         // '}' is at byte 47
		{"EOF", 49, 5, 1},                   // EOF after final '\n' is treated as new line start
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pos := reg.PositionAt(sourceID, tt.byteOffset)
			if !pos.IsValid() {
				t.Fatalf("PositionAt(%d) returned zero Position", tt.byteOffset)
			}
			if pos.Line != tt.wantLine {
				t.Errorf("PositionAt(%d).Line = %d; want %d (%s)",
					tt.byteOffset, pos.Line, tt.wantLine, tt.name)
			}
			if pos.Column != tt.wantColumn {
				t.Errorf("PositionAt(%d).Column = %d; want %d (%s)",
					tt.byteOffset, pos.Column, tt.wantColumn, tt.name)
			}
		})
	}
}

func TestRegistry_ConcurrentRegister(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()

	yammmtest.RunConcurrent(100, 1, func() {
		sourceID := yammmtest.Must(location.NewSourceID("test://concurrent.yammm"))
		content := []byte("type Test {}")
		_ = reg.Register(sourceID, content)
	})

	sourceID := yammmtest.Must(location.NewSourceID("test://concurrent.yammm"))
	content, ok := reg.ContentBySource(sourceID)
	if !ok {
		t.Fatal("ContentBySource() returned false after concurrent registration")
	}
	if string(content) != "type Test {}" {
		t.Errorf("ContentBySource() = %q; want %q", content, "type Test {}")
	}
}

func TestRegistry_ConcurrentRead(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://concurrent-read.yammm"))
	content := []byte("hello\nworld\n日本語\n")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	yammmtest.RunConcurrent(100, 1, func() {
		_, _ = reg.ContentBySource(sourceID)
		_ = reg.PositionAt(sourceID, 5)
		_, _ = reg.LineStartByte(sourceID, 2)
		_ = reg.Has(sourceID)
		_ = reg.Keys()
	})
}

func TestRegistry_ConcurrentRegisterAndRead(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	const numSources = 10
	const numReaders = 50

	var wg sync.WaitGroup

	for i := range numSources {
		wg.Go(func() {
			sourceID := yammmtest.Must(location.NewSourceID(fmt.Sprintf("test://source%d.yammm", i)))
			content := fmt.Appendf(nil, "content for source %d", i)
			_ = reg.Register(sourceID, content)
		})
	}

	for range numReaders {
		wg.Go(func() {
			// A source may not be registered yet.
			for i := range numSources {
				sourceID := yammmtest.Must(location.NewSourceID(fmt.Sprintf("test://source%d.yammm", i)))
				_, _ = reg.ContentBySource(sourceID)
				_ = reg.PositionAt(sourceID, 0)
				_ = reg.Has(sourceID)
			}
			_ = reg.Keys()
		})
	}

	wg.Wait()
}

func TestRegistry_PositionAt_MidRuneOffset_CJK(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://midrune_cjk.yammm"))
	// 日 is bytes 0-2, 本 3-5 and 語 6-8.
	content := []byte("日本語")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		name       string
		byteOffset int
		wantColumn int
	}{
		{"at first rune boundary", 0, 1},
		{"mid first rune byte 1", 1, 1},
		{"mid first rune byte 2", 2, 1},
		{"at second rune boundary", 3, 2},
		{"mid second rune byte 1", 4, 2},
		{"mid second rune byte 2", 5, 2},
		{"at third rune boundary", 6, 3},
		{"mid third rune byte 1", 7, 3},
		{"mid third rune byte 2", 8, 3},
		{"EOF", 9, 4},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pos := reg.PositionAt(sourceID, tt.byteOffset)
			if !pos.IsValid() {
				t.Fatalf("PositionAt(%d) returned zero Position", tt.byteOffset)
			}
			if pos.Column != tt.wantColumn {
				t.Errorf("PositionAt(%d).Column = %d; want %d (floor semantics)",
					tt.byteOffset, pos.Column, tt.wantColumn)
			}
		})
	}
}

func TestRegistry_PositionAt_MidRuneOffset_Latin(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://midrune_latin.yammm"))
	// é is bytes 3-4.
	content := []byte("café")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		name       string
		byteOffset int
		wantColumn int
	}{
		{"at 'c'", 0, 1},
		{"at 'a'", 1, 2},
		{"at 'f'", 2, 3},
		{"at 'é' (2-byte char)", 3, 4},
		{"mid 'é'", 4, 4}, // floor to column 4
		{"EOF", 5, 5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pos := reg.PositionAt(sourceID, tt.byteOffset)
			if !pos.IsValid() {
				t.Fatalf("PositionAt(%d) returned zero Position", tt.byteOffset)
			}
			if pos.Column != tt.wantColumn {
				t.Errorf("PositionAt(%d).Column = %d; want %d (floor semantics)",
					tt.byteOffset, pos.Column, tt.wantColumn)
			}
		})
	}
}

func TestRegistry_PositionAt_MidRuneOffset_Emoji(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://midrune_emoji.yammm"))
	// 🔥 is bytes 1-4.
	content := []byte("a🔥b")

	if err := reg.Register(sourceID, content); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	tests := []struct {
		name       string
		byteOffset int
		wantColumn int
	}{
		{"at 'a'", 0, 1},
		{"at emoji (4-byte char)", 1, 2},
		{"mid emoji byte 2", 2, 2},
		{"mid emoji byte 3", 3, 2},
		{"mid emoji byte 4", 4, 2},
		{"at 'b'", 5, 3},
		{"EOF", 6, 4},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pos := reg.PositionAt(sourceID, tt.byteOffset)
			if !pos.IsValid() {
				t.Fatalf("PositionAt(%d) returned zero Position", tt.byteOffset)
			}
			if pos.Column != tt.wantColumn {
				t.Errorf("PositionAt(%d).Column = %d; want %d (floor semantics)",
					tt.byteOffset, pos.Column, tt.wantColumn)
			}
		})
	}
}

func TestComputeLineOffsets(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		want    []int
	}{
		{"empty", "", []int{0}},
		{"no newline", "hello", []int{0}},
		{"single LF", "a\nb", []int{0, 2}},
		{"multiple LF", "a\nb\nc", []int{0, 2, 4}},
		{"trailing LF", "a\n", []int{0, 2}},
		{"CRLF", "a\r\nb", []int{0, 3}},
		{"multiple CRLF", "a\r\nb\r\nc", []int{0, 3, 6}},
		{"mixed", "a\nb\r\nc", []int{0, 2, 5}},
		{"bare CR", "a\rb", []int{0, 2}},
		{"empty lines LF", "\n\n", []int{0, 1, 2}},
		{"empty lines CRLF", "\r\n\r\n", []int{0, 2, 4}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := computeLineOffsets([]byte(tt.content))
			if len(got) != len(tt.want) {
				t.Fatalf("computeLineOffsets(%q) len = %d; want %d", tt.content, len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("computeLineOffsets(%q)[%d] = %d; want %d", tt.content, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestComputeRuneOffsets(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		want    []int
	}{
		{"empty", "", []int{}},
		{"ASCII", "abc", []int{0, 1, 2}},
		{"CJK", "日本語", []int{0, 3, 6}},
		{"mixed", "a日b本c", []int{0, 1, 4, 5, 8}},
		{"2-byte char", "café", []int{0, 1, 2, 3}},
		{"4-byte char", "a🔥b", []int{0, 1, 5}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := computeRuneOffsets([]byte(tt.content))
			if len(got) != len(tt.want) {
				t.Fatalf("computeRuneOffsets(%q) len = %d; want %d", tt.content, len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("computeRuneOffsets(%q)[%d] = %d; want %d", tt.content, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestFindLine(t *testing.T) {
	t.Parallel()

	lineOffsets := []int{0, 2, 4}

	tests := []struct {
		byteOffset int
		wantLine   int
	}{
		{0, 1}, // start of line 1
		{1, 1}, // newline of line 1
		{2, 2}, // start of line 2
		{3, 2}, // newline of line 2
		{4, 3}, // start of line 3
		{5, 3}, // EOF (one past last char)
	}

	for _, tt := range tests {
		got := findLine(lineOffsets, tt.byteOffset)
		if got != tt.wantLine {
			t.Errorf("findLine(offsets, %d) = %d; want %d", tt.byteOffset, got, tt.wantLine)
		}
	}
}

func BenchmarkRegistry_Register(b *testing.B) {
	content := []byte("type Person {\n  name: string\n  age: int\n}\n")

	for b.Loop() {
		reg := NewRegistry()
		sourceID := yammmtest.Must(location.NewSourceID("test://bench.yammm"))
		_ = reg.Register(sourceID, content)
	}
}

func BenchmarkRegistry_PositionAt(b *testing.B) {
	reg := NewRegistry()
	sourceID := yammmtest.Must(location.NewSourceID("test://bench.yammm"))
	content := []byte("type Person {\n  name: string\n  age: int\n}\n")
	_ = reg.Register(sourceID, content)

	b.ResetTimer()
	for b.Loop() {
		_ = reg.PositionAt(sourceID, 25)
	}
}

func BenchmarkComputeLineOffsets_LargeFile(b *testing.B) {
	var content []byte
	for range 1000 {
		content = append(content, []byte("type Person { name: string; age: int }\n")...)
	}

	b.ResetTimer()
	for b.Loop() {
		_ = computeLineOffsets(content)
	}
}

func BenchmarkComputeRuneOffsets_LargeFile(b *testing.B) {
	var content []byte
	for range 1000 {
		content = append(content, []byte("type 人物 { 名前: string; 年齢: int }\n")...)
	}

	b.ResetTimer()
	for b.Loop() {
		_ = computeRuneOffsets(content)
	}
}
