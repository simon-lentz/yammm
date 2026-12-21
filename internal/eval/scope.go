package eval

import (
	"maps"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/expr"
)

// Scope binds names to values for an expression: an instance's members, $self, and the variables a lambda
// binds. It is immutable, so one Scope serves concurrent evaluations.
type Scope struct {
	props immutable.Properties
	vars  map[string]immutable.Value
}

// PropertyScopeOf returns a Scope over m, with $self bound to it. Nothing is copied.
func PropertyScopeOf(m immutable.Properties) *Scope {
	return &Scope{
		props: m,
		vars:  map[string]immutable.Value{expr.SelfVariable: immutable.Wrap(m)},
	}
}

// Lookup returns the value of a variable of exactly that name, or else of the member so declared. It returns
// false if neither exists.
func (s *Scope) Lookup(name string) (immutable.Value, bool) {
	if v, ok := s.vars[name]; ok {
		return v, true
	}
	return s.props.Get(name)
}

// WithVar returns a new Scope that also binds name, shadowing an earlier binding of it.
func (s *Scope) WithVar(name string, value any) *Scope {
	newVars := make(map[string]immutable.Value, len(s.vars)+1)
	maps.Copy(newVars, s.vars)
	newVars[name] = immutable.Wrap(value)
	return &Scope{
		props: s.props,
		vars:  newVars,
	}
}
