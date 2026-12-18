package doclint

import "fmt"

// TB is the slice of testing.TB these gates use. testing.TB cannot be implemented outside the standard
// library, so no test could reach a gate's failure path through it.
type TB interface {
	Helper()
	Errorf(format string, args ...any)
}

// AssertNoDanglingLinks reports every doc link under root that names nothing, and every bracketed unexported
// name that go doc shows with its brackets. It returns how many links it resolved. A walk that reaches no
// source resolves none, so the caller holds a floor.
func AssertNoDanglingLinks(t TB, root string) (checked int) {
	t.Helper()
	m, err := Load(root)
	if err != nil {
		t.Errorf("loading %s: %v", root, err)
		return 0
	}
	dangling, checked := m.Dangling()
	for _, l := range dangling {
		t.Errorf("%s: doc link [%s] resolves to nothing%s", l.Pos, l.Text, m.suffix(l))
	}
	for _, l := range m.literalNames() {
		t.Errorf("%s: go doc shows [%s] with its brackets, since the name is unexported", l.pos, l.name)
	}
	return checked
}

// suffix names the package a link was resolved against, when it is not the referencing one.
func (m *Module) suffix(l Link) string {
	if l.ImportPath == "" {
		return ""
	}
	if _, ok := m.byImport[l.ImportPath]; !ok {
		return fmt.Sprintf(" (the module has no package %s)", l.ImportPath)
	}
	return fmt.Sprintf(" (looked for %q in %s)", key(l), l.ImportPath)
}
