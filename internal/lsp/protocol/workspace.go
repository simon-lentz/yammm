package protocol

type WorkspaceFolder struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

type DidChangeWatchedFilesParams struct {
	Changes []FileEvent `json:"changes"`
}

type FileEvent struct {
	URI  string   `json:"uri"`
	Type UInteger `json:"type"`
}

const (
	FileChangeTypeCreated UInteger = 1
	FileChangeTypeChanged UInteger = 2
	FileChangeTypeDeleted UInteger = 3
)
