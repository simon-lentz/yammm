package protocol

// InitializeParams holds the fields of initialize that the server reads.
type InitializeParams struct {
	ClientInfo   *ClientInfo        `json:"clientInfo,omitempty"`
	RootURI      *string            `json:"rootUri"`
	Capabilities ClientCapabilities `json:"capabilities"`
}

type ClientInfo struct {
	Name    string  `json:"name"`
	Version *string `json:"version,omitempty"`
}

type InitializeResult struct {
	Capabilities ServerCapabilities          `json:"capabilities"`
	ServerInfo   *InitializeResultServerInfo `json:"serverInfo,omitempty"`
}

type InitializeResultServerInfo struct {
	Name    string  `json:"name"`
	Version *string `json:"version,omitempty"`
}

type InitializedParams struct{}

type SetTraceParams struct {
	Value string `json:"value"`
}

type ClientCapabilities struct {
	TextDocument *TextDocumentClientCapabilities `json:"textDocument,omitempty"`
}

type TextDocumentClientCapabilities struct {
	Hover          *HoverClientCapabilities              `json:"hover,omitempty"`
	Completion     *CompletionClientCapabilities         `json:"completion,omitempty"`
	Definition     *DefinitionClientCapabilities         `json:"definition,omitempty"`
	DocumentSymbol *DocumentSymbolClientCapabilities     `json:"documentSymbol,omitempty"`
	Formatting     *DocumentFormattingClientCapabilities `json:"formatting,omitempty"`
}

type HoverClientCapabilities struct {
	ContentFormat []MarkupKind `json:"contentFormat,omitempty"`
}

type CompletionClientCapabilities struct {
	CompletionItem *CompletionClientCapabilitiesItem `json:"completionItem,omitempty"`
}

type CompletionClientCapabilitiesItem struct {
	SnippetSupport *bool `json:"snippetSupport,omitempty"`
}

type DefinitionClientCapabilities struct{}

type DocumentSymbolClientCapabilities struct{}

type DocumentFormattingClientCapabilities struct {
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type RegistrationParams struct {
	Registrations []Registration `json:"registrations"`
}

type Registration struct {
	ID              string `json:"id"`
	Method          string `json:"method"`
	RegisterOptions any    `json:"registerOptions,omitempty"`
}

type TextDocumentRegistrationOptions struct {
	DocumentSelector []DocumentFilter `json:"documentSelector"`
}

type DocumentFilter struct {
	Language string `json:"language,omitempty"`
	Scheme   string `json:"scheme,omitempty"`
}

type ServerCapabilities struct {
	TextDocumentSync           any                `json:"textDocumentSync,omitempty"`
	CompletionProvider         *CompletionOptions `json:"completionProvider,omitempty"`
	HoverProvider              any                `json:"hoverProvider,omitempty"`
	DefinitionProvider         any                `json:"definitionProvider,omitempty"`
	DocumentSymbolProvider     any                `json:"documentSymbolProvider,omitempty"`
	DocumentFormattingProvider any                `json:"documentFormattingProvider,omitempty"`
}
