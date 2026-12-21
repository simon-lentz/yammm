// Package emphasis reaches for a syntax go/doc/comment does not have.
package emphasis

// Shouty is documented with **emphasis go/doc renders literally**.
func Shouty() {}

// Fenced opens a code fence, which go/doc/comment does not have:
//
// ```go
// Fenced()
// ```
func Fenced() {}

// Listed lists:
//
//   - an item with *stars* in it
func Listed() {}

// Items writes a star in each of two items, which is no emphasis:
//
//   - a *star
//   - and a star* later
func Items() {}

// FencedItem opens a code fence in its second item:
//
//   - an item
//   - ```go
func FencedItem() {}
