package protocol

import "slices"

type TextDocumentSyncKind = Integer

const (
	TextDocumentSyncKindNone        TextDocumentSyncKind = 0
	TextDocumentSyncKindFull        TextDocumentSyncKind = 1
	TextDocumentSyncKindIncremental TextDocumentSyncKind = 2
)

type TextDocumentSyncOptions struct {
	OpenClose *bool                 `json:"openClose,omitempty"`
	Change    *TextDocumentSyncKind `json:"change,omitempty"`
}

type DidOpenTextDocumentParams struct {
	TextDocument TextDocumentItem `json:"textDocument"`
}

// ContentChange is one change of a didChange notification. Text is the whole document when Range is nil, and
// replaces Range otherwise.
type ContentChange struct {
	Range *Range `json:"range,omitempty"`
	Text  string `json:"text"`
}

func (c ContentChange) IsFullSync() bool {
	return c.Range == nil
}

type DidChangeTextDocumentParams struct {
	TextDocument   VersionedTextDocumentIdentifier `json:"textDocument"`
	ContentChanges []ContentChange                 `json:"contentChanges"`
}

// ExtractFullSyncText returns the text of the last whole-document change, or false when there is none.
func ExtractFullSyncText(changes []ContentChange) (string, bool) {
	for _, change := range slices.Backward(changes) {
		if change.IsFullSync() {
			return change.Text, true
		}
	}
	return "", false
}

type DidCloseTextDocumentParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}
