package eval

import (
	"maps"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/expr"
)

// Scope binds names to values for an expression. It is immutable, so one Scope serves concurrent evaluations.
type Scope interface {
	// Lookup returns the value of a variable of exactly that name, or else of the member so declared. It
	// returns false if neither exists.
	Lookup(name string) (immutable.Value, bool)

	// WithVar returns a new Scope that also binds name, shadowing an earlier binding of it.
	WithVar(name string, value any) Scope
}

// PropertyScopeOf returns a Scope over m, with $self bound to it. Nothing is copied.
func PropertyScopeOf(m immutable.Properties) Scope {
	return &propertyScope{
		props: m,
		vars:  map[string]immutable.Value{expr.SelfVariable: immutable.Wrap(m)},
	}
}

type propertyScope struct {
	props immutable.Properties
	vars  map[string]immutable.Value
}

func (s *propertyScope) Lookup(name string) (immutable.Value, bool) {
	if v, ok := s.vars[name]; ok {
		return v, true
	}
	return s.props.Get(name)
}

func (s *propertyScope) WithVar(name string, value any) Scope {
	newVars := make(map[string]immutable.Value, len(s.vars)+1)
	maps.Copy(newVars, s.vars)
	newVars[name] = immutable.Wrap(value)
	return &propertyScope{
		props: s.props,
		vars:  newVars,
	}
}
