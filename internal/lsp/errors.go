package lsp

import "errors"

// ErrExitWithoutShutdown is what [Server.RunStdio] returns when the client sent exit before shutdown, which
// the protocol answers with exit code 1.
var ErrExitWithoutShutdown = errors.New("the client sent exit before shutdown")
