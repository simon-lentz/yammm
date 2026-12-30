package gogen

import (
	"bytes"
	"fmt"
)

// dateGoName is the emitted Date type. reservedNames always holds it, so no entity's name depends on whether
// a Date position exists.
const dateGoName = "Date"

// dateCodecHelpers is the functions every Date codec delegates to. Their names are unexported and
// schema-derived ones never are, so they need no reservation.
const dateCodecHelpers = `// appendDateText appends t to b in the form YYYY-MM-DD. It refuses a year outside
// 0 to 9999, which Format writes in another form.
func appendDateText(b []byte, t time.Time) ([]byte, error) {
	s := t.Format(time.DateOnly)
	if _, err := time.Parse(time.DateOnly, s); err != nil {
		return nil, err
	}
	return append(b, s...), nil
}

// unmarshalDateText parses text in the form YYYY-MM-DD into *dst.
func unmarshalDateText(text []byte, dst *time.Time) error {
	t, err := time.Parse(time.DateOnly, string(text))
	if err != nil {
		return err
	}
	*dst = t
	return nil
}

// marshalDate renders t as a JSON string holding the text of appendDateText.
func marshalDate(t time.Time) ([]byte, error) {
	text, err := appendDateText(nil, t)
	if err != nil {
		return nil, err
	}
	return json.Marshal(string(text))
}

// unmarshalDate parses a JSON string in the form YYYY-MM-DD into *dst. A JSON
// null leaves *dst unchanged, as time.Time's own UnmarshalJSON does.
func unmarshalDate(b []byte, dst *time.Time) error {
	if string(b) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	return unmarshalDateText([]byte(s), dst)
}

`

// writeDateDecl writes a struct embedding time.Time whose JSON and text methods exchange YYYY-MM-DD, the text
// the validator reads. AppendText is one of them, since encoding/json and log/slog call it before MarshalText.
func writeDateDecl(w *bytes.Buffer, name string) {
	fmt.Fprintf(w, "// %s reads and writes YYYY-MM-DD in its JSON and text methods.\n", name)
	fmt.Fprintf(w, "type %s struct{ time.Time }\n\n", name)
	fmt.Fprintf(w, "func (v %s) MarshalJSON() ([]byte, error) { return marshalDate(v.Time) }\n\n", name)
	fmt.Fprintf(w, "func (v *%s) UnmarshalJSON(b []byte) error { return unmarshalDate(b, &v.Time) }\n\n", name)
	fmt.Fprintf(w, "func (v %s) AppendText(b []byte) ([]byte, error) { return appendDateText(b, v.Time) }\n\n", name)
	fmt.Fprintf(w, "func (v %s) MarshalText() ([]byte, error) { return appendDateText(nil, v.Time) }\n\n", name)
	fmt.Fprintf(w, "func (v *%s) UnmarshalText(b []byte) error { return unmarshalDateText(b, &v.Time) }\n\n", name)
}

// emitTimestampDecl writes a struct embedding time.Time alone: the promoted codec exchanges RFC 3339 with
// nanoseconds, the text a Timestamp is stored as.
func (g *generator) emitTimestampDecl(name string) {
	g.needsTime = true
	fmt.Fprintf(g.buf, "type %s struct{ time.Time }\n\n", name)
}
