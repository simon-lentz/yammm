//go:build !goexperiment.jsonv2

package jsondata

// nestingFromRoot is false for encoding/json's version 1, which counts the nesting limit within each value
// Decode reads.
const nestingFromRoot = false
