package schema

import (
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/location"
)

// AnnotationArgKind is the semantic role of an annotation argument, set when the schema is loaded. The zero
// value names no role, and no argument of a loaded schema holds it.
type AnnotationArgKind uint8

const (
	// ArgPropertyRef marks an argument that names a property of the type, such as a member of an @@index.
	ArgPropertyRef AnnotationArgKind = iota + 1
	// ArgKeyword marks an argument from a fixed keyword set, such as the similarity function of
	// @vector(cosine).
	ArgKeyword
)

// String returns the canonical lowercase label for the argument kind.
func (k AnnotationArgKind) String() string {
	//exhaustive:enforce
	switch k {
	case ArgPropertyRef:
		return "property-ref"
	case ArgKeyword:
		return "keyword"
	default:
		return fmt.Sprintf("AnnotationArgKind(%d)", uint8(k))
	}
}

type annotationTokenKind uint8

const (
	tokenIdentifier annotationTokenKind = iota
	tokenLiteral                        // a number, boolean or regex
	tokenString                         // text is unquoted, raw is the source spelling
)

// AnnotationArg is one argument of an annotation. It is immutable.
type AnnotationArg struct {
	text      string
	tokenKind annotationTokenKind
	kind      AnnotationArgKind
	span      location.Span

	// raw is the source spelling of a quoted string, and empty for every other kind.
	raw string
}

// Text returns the source text of the argument (a string literal is unquoted).
func (a AnnotationArg) Text() string { return a.text }

func (a AnnotationArg) Kind() AnnotationArgKind { return a.kind }

func (a AnnotationArg) Span() location.Span { return a.span }

func (a AnnotationArg) isLiteral() bool {
	return a.tokenKind == tokenLiteral || a.tokenKind == tokenString
}

// displayText returns the argument in its source spelling, delimiters included, for a message to echo.
func (a AnnotationArg) displayText() string {
	if a.tokenKind == tokenString {
		return a.raw
	}
	return a.text
}

// Annotation is a validated @name or @@name decorator carried on a property or type. Its meaning, such as DDL
// emission, lives in its readers. It is immutable.
type Annotation struct{ *annotationState }

// IsZero reports whether the handle names no record.
func (a Annotation) IsZero() bool { return a.annotationState == nil }

type annotationState struct {
	name string
	args []AnnotationArg
	doc  string
	span location.Span

	// detachedFrom is the line of the property this annotation binds to, set when it or an earlier annotation
	// of the property begins a line. Zero means attached.
	detachedFrom int
}

func newAnnotation(name string, args []AnnotationArg, doc string, span location.Span) Annotation {
	return Annotation{&annotationState{name: name, args: args, doc: doc, span: span}}
}

func (a Annotation) setDetachedFrom(line int) { a.detachedFrom = line }

// Name returns the annotation name, without the @ or @@ sigil.
func (a Annotation) Name() string { return a.name }

// Args returns a copy of the annotation's arguments in source order.
func (a Annotation) Args() []AnnotationArg { return slices.Clone(a.args) }

func (a Annotation) argCount() int { return len(a.args) }

// Documentation returns the leading doc comment. Only a type-level (@@name) annotation can hold one.
func (a Annotation) Documentation() string { return a.doc }

func (a Annotation) Span() location.Span { return a.span }

// setArgKind mutates the argument in place, so it is called only before the owning type is sealed.
func (a Annotation) setArgKind(i int, kind AnnotationArgKind) {
	a.args[i].kind = kind
}

// identity returns the annotation's deduplication key. The token kind tells a bare cosine from the string
// "cosine", and the length keeps apart two argument lists whose values hold a NUL.
func (a Annotation) identity() string {
	const sep = "\x00"
	var b strings.Builder
	b.WriteString(a.name)
	for _, arg := range a.args {
		fmt.Fprintf(&b, "%s%d%s%d%s", sep, arg.tokenKind, sep, len(arg.text), sep)
		b.WriteString(arg.text)
	}
	return b.String()
}
