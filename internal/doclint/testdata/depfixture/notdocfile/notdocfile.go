// Package notdocfile carries its dependency row in a file not named doc.go.
//
// # Dependencies
//
//	notdocfile  ──imports──▶  leaf, other
package notdocfile

import _ "depfixture/leaf"
