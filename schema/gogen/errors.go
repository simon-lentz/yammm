package gogen

import "errors"

// ErrInvalidPackageName marks a [WithPackageName] value that [CheckPackageName] refuses. The message names the
// value.
var ErrInvalidPackageName = errors.New("gogen: invalid package name")

// ErrInvalidInitialism marks a [WithInitialisms] acronym that [CheckInitialism] refuses. The message names the
// acronym.
var ErrInvalidInitialism = errors.New("gogen: invalid initialism")
