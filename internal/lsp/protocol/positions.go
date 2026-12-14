package protocol

// Position is a zero-based line and character, the character in UTF-16 code units.
type Position struct {
	Line      UInteger `json:"line"`
	Character UInteger `json:"character"`
}

type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}
