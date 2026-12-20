package protocol

type CompletionParams struct {
	TextDocumentPositionParams
}

type CompletionOptions struct {
	TriggerCharacters []string `json:"triggerCharacters,omitempty"`
}

type CompletionItem struct {
	Label            string              `json:"label"`
	Kind             *CompletionItemKind `json:"kind,omitempty"`
	Detail           *string             `json:"detail,omitempty"`
	InsertText       *string             `json:"insertText,omitempty"`
	InsertTextFormat *InsertTextFormat   `json:"insertTextFormat,omitempty"`
	SortText         *string             `json:"sortText,omitempty"`
}

type CompletionItemKind = Integer

const (
	CompletionItemKindClass         CompletionItemKind = 7
	CompletionItemKindValue         CompletionItemKind = 12
	CompletionItemKindKeyword       CompletionItemKind = 14
	CompletionItemKindSnippet       CompletionItemKind = 15
	CompletionItemKindTypeParameter CompletionItemKind = 25
)

type InsertTextFormat = Integer

const InsertTextFormatSnippet InsertTextFormat = 2
