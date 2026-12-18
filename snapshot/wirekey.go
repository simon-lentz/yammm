package snapshot

import (
	"encoding/json"
	"fmt"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// unreadableWireComponent returns the index of the first key component that [graph.ParseKey] does not read
// back as written, or -1.
func unreadableWireComponent(key []any) int {
	for i, v := range key {
		switch v := v.(type) {
		case []any, map[string]any:
			return i
		case json.Number:
			// An integer past int64 addresses nothing, and 1.0 renders as another address than the one the
			// document states.
			if !readsBack("[" + v.String() + "]") {
				return i
			}
		case float64:
			// A negative zero renders otherwise.
			written, err := json.Marshal([]any{v})
			if err != nil || !readsBack(string(written)) {
				return i
			}
		}
	}
	return -1
}

// literalWireKey renders key with each number as the document spells it.
func literalWireKey(key []any) string {
	if key == nil {
		return "[]"
	}
	literal, _ := json.Marshal(key) //nolint:errchkjson // a decoded key always marshals
	return string(literal)
}

// checkReferenceKey refuses a key a record states for a root of the type at row when a component does not
// read back or is respelled, and reports whether it stands. A row of -1 names no type.
func (sd *streamDecoder) checkReferenceKey(what string, row int, key []any) bool {
	if i := unreadableWireComponent(key); i >= 0 {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("%s %s, whose component %d is not a scalar graph.ParseKey reads back", what, diag.CutValue(literalWireKey(key)), i)).
			WithDetail(diag.DetailKeyPK, literalWireKey(key)).
			Build())
		return false
	}
	pos, text, ok := sd.respelledAt(row, key)
	if !ok {
		return true
	}
	sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
		fmt.Sprintf("%s %s, which %s", what, diag.CutValue(literalWireKey(key)), respelledReason(pos, text))).
		WithDetail(diag.DetailKeyType, sd.refAt(row)).
		WithDetail(diag.DetailKeyPK, literalWireKey(key)).
		Build())
	return false
}

// rowOr returns row where ok holds, else -1, the row of no type.
func rowOr(row int, ok bool) int {
	if ok {
		return row
	}
	return -1
}

// respelled returns the text c stores for a string component and whether the component is spelled otherwise.
// One c cannot render is not respelled, and revalidation judges its value.
func respelled(component any, c schema.Constraint) (string, bool) {
	written, ok := component.(string)
	if !ok {
		return "", false
	}
	stored, _ := value.Canonical(written, c) //nolint:errcheck // on error it returns written unchanged, which is no respelling
	text, isText := stored.(string)
	return text, isText && text != written
}

func respelledReason(pos wireKeyPosition, text string) string {
	return fmt.Sprintf("spells component %d in a form its %s key property %q does not store; it stores %s",
		pos.index, schema.ResolveAlias(pos.constraint).Kind(), pos.name, diag.QuoteValue(text))
}

// respelledAt returns the first key position of the type at row whose component in key is respelled, and its
// stored text.
func (sd *streamDecoder) respelledAt(row int, key []any) (wireKeyPosition, string, bool) {
	for _, pos := range sd.rowKeyPositions(row) {
		if pos.index >= len(key) {
			break
		}
		if text, ok := respelled(key[pos.index], pos.constraint); ok {
			return pos, text, true
		}
	}
	return wireKeyPosition{}, "", false
}

// untextReason states why key component i is refused when it is not a JSON string. Every primary-key kind
// stores text.
func untextReason(i int, component any, name string) (string, bool) {
	// A list and a map are refused before this, so any other form is a number.
	form := "number"
	switch component.(type) {
	case string:
		return "", false
	case bool:
		form = "boolean"
	case nil:
		form = "null"
	}
	return fmt.Sprintf("holds component %d as a JSON %s; its key property %q stores text", i, form, name), true
}

// keyFormFault states why key component i is not the text, spelled as c renders it, that its key property name
// stores. c is the property's constraint, or nil.
func keyFormFault(i int, component any, name string, c schema.Constraint) (string, bool) {
	if text, ok := untextReason(i, component, name); ok {
		return text, true
	}
	if text, ok := respelled(component, c); ok {
		return respelledReason(wireKeyPosition{index: i, constraint: c, name: name}, text), true
	}
	return "", false
}

func readsBack(written string) bool {
	back, err := graph.ParseKey(written)
	return err == nil && graph.FormatKey(back...) == written
}

func keyArity(t schema.Type) int {
	n := 0
	for range t.PrimaryKeys() {
		n++
	}
	return n
}

func canonicalizingConstraint(positions []wireKeyPosition, i int) schema.Constraint {
	for _, pos := range positions {
		if pos.index == i {
			return pos.constraint
		}
	}
	return nil
}

// wireComponentAgrees reports whether a stored key component and its property hold one value in the form c
// stores, as graph's keyComponentAgrees decides it. An integer and a float never agree, though 1 and 1.0
// render alike.
func wireComponentAgrees(component, property any, c schema.Constraint) bool {
	x, y := readScalar(component), readScalar(property)
	if xs, ok := x.(string); ok {
		if ys, ok := y.(string); ok && xs == ys {
			return true
		}
	}
	if c != nil {
		if cx, err := value.Canonical(x, c); err == nil {
			x = cx
		}
		if cy, err := value.Canonical(y, c); err == nil {
			y = cy
		}
	}
	switch xv := x.(type) {
	case string:
		if yv, ok := y.(string); ok {
			return xv == yv
		}
	case int64:
		if yv, ok := y.(int64); ok {
			return xv == yv
		}
	case bool:
		if yv, ok := y.(bool); ok {
			return xv == yv
		}
	}
	kx, _ := value.Classify(x)
	ky, _ := value.Classify(y)
	return kx == ky && immutable.WrapKey([]any{x}).String() == immutable.WrapKey([]any{y}).String()
}

// readScalar reads a number by the value rule and returns any other value as held. It rewrites no list or
// map, since revalidation reads them as written.
func readScalar(v any) any {
	if _, ok := v.(json.Number); ok {
		return value.Read(v)
	}
	return v
}

// formatWireKey renders a wire key as [immutable.Key.String] does.
func formatWireKey(key []any) string {
	if key == nil {
		return "[]"
	}
	k := immutable.WrapKey(readWireKey(key))
	return k.String()
}

// canonicalWireKey renders key, one value per key property of the row's type, as the address it names, each value
// in the text its kind stores. A component the constraint cannot render stays as written.
func (sd *streamDecoder) canonicalWireKey(row int, key []any) string {
	components := readWireKey(key)
	for _, pos := range sd.rowKeyPositions(row) {
		if canonical, err := value.Canonical(components[pos.index], pos.constraint); err == nil {
			components[pos.index] = canonical
		}
	}
	return immutable.WrapKey(components).String()
}

// wireKeyPosition is one key component whose kind has a canonical form.
type wireKeyPosition struct {
	index      int
	constraint schema.Constraint
	name       string
}

// rowKeyPositions returns the canonicalizing key positions of a table row, building the whole table on first
// use.
func (sd *streamDecoder) rowKeyPositions(row int) []wireKeyPosition {
	if sd.schema.IsZero() || row < 0 || row >= len(sd.tableIDs) {
		return nil
	}
	if sd.keyPositions == nil {
		sd.keyPositions = make([][]wireKeyPosition, len(sd.tableIDs))
		for r, id := range sd.tableIDs {
			t, ok := sd.schema.TypeByID(id)
			if !ok {
				continue
			}
			i := 0
			for pk := range t.PrimaryKeys() {
				if value.Canonicalizes(pk.Constraint()) {
					sd.keyPositions[r] = append(sd.keyPositions[r], wireKeyPosition{index: i, constraint: pk.Constraint(), name: pk.Name()})
				}
				i++
			}
		}
	}
	return sd.keyPositions[row]
}

// readWireKey reads a copy of key by the value rule, so a later refusal can still quote the document's own
// numbers.
func readWireKey(s []any) []any {
	if s == nil {
		return nil
	}
	result := make([]any, len(s))
	for i, v := range s {
		result[i] = value.Read(copyWireValue(v))
	}
	return result
}
