package markdown

import (
	"strings"
	"testing"
)

// GitHub autolinks a www host, a URL and an email address even through backslash escapes and entity codes.
func TestMarshal_SchemaTextIsNeverALink(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": `schema "app"

import "mid.yammm" as m

type Car {
	id String primary
	--> AT (one) m.Hub
	! "mail a@b.com or visit https://x.org/p" id != ""
	! "see www.example.com" id != "x"
}
`,
		"mid.yammm": `schema "mid"

import "far.yammm" as f

type Hub extends f.Base {
	id String primary
	tag Enum["a` + "`" + `b a@b.com WWW.q.org ftp://h", "z"]
	--> OWNER (one) f.Person
}
`,
		"far.yammm": `schema "far"

type Person {
	id String primary
}

abstract type Base {
	note String
}
`,
	})

	assertLines(t, doc,
		"-   \"mail a<span></span>@b.com or visit https<span></span>://x.org/p\"",
		"-   \"see www<span></span>.example.com\"",
	)
	if want := "<code>Enum&#91;\"a&#96;b a<span></span>@b.com WWW<span></span>.q.org ftp<span></span>://h\", \"z\"&#93;</code>"; !strings.Contains(doc, want) {
		t.Errorf("document holds no code cell %q:\n%s", want, doc)
	}
}
