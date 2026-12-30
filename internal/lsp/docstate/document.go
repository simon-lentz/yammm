// Package docstate holds the text of the open documents.
package docstate

// Document is an open document in the workspace. It holds no identity: each analysis resolves its URI again,
// so a link retargeted since the document opened is analysed as the file it names now.
type Document struct {
	URI       string
	Version   int
	Text      string
	OpenOrder int
}

// Snapshot is a point-in-time view of a document. Callers must not modify what it points at.
type Snapshot struct {
	URI     string
	Version int
	Text    string
}
