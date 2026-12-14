//go:build goexperiment.jsonv2

package jsondata

// nestingFromRoot is true for encoding/json's version 2, the default from Go 1.27, which counts the nesting
// limit from the root.
const nestingFromRoot = true
