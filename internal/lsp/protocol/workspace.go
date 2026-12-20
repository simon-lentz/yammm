package protocol

type DidChangeWatchedFilesParams struct {
	Changes []FileEvent `json:"changes"`
}

type FileEvent struct {
	URI  string   `json:"uri"`
	Type UInteger `json:"type"`
}
