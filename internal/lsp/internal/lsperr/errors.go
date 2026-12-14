// Package lsperr defines sentinel errors that classify an error in the server's log.
package lsperr

import "errors"

var ErrInvalidURI = errors.New("invalid document URI")
