package eval

import (
	"maps"

	"github.com/simon-lentz/yammm/immutable"
)

// EmptyScope returns a Scope with no bindings.
func EmptyScope() Scope {
	return &mapScope{
		vars: make(map[string]immutable.Value),
	}
}

// PropertyScopeFromMap returns a Scope over a copy of props, with $self bound to it.
func PropertyScopeFromMap(props map[string]any) Scope {
	return PropertyScopeOf(immutable.WrapProperties(props))
}

// mapScope is a Scope of variables alone.
type mapScope struct {
	vars map[string]immutable.Value
}

func (s *mapScope) Lookup(name string) (immutable.Value, bool) {
	v, ok := s.vars[name]
	return v, ok
}

func (s *mapScope) WithVar(name string, value any) Scope {
	newVars := make(map[string]immutable.Value, len(s.vars)+1)
	maps.Copy(newVars, s.vars)
	newVars[name] = immutable.Wrap(value)
	return &mapScope{vars: newVars}
}
