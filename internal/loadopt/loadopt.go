// Package loadopt carries the schema load options that only this module's own programs pass. No consumer
// outside the module needs one, so none is public API.
//
// The schema package sets each hook in its init, and a caller that imports schema to load with the option has
// run that init. Each hook returns a schema.Option as any, since schema imports this package.
package loadopt

// CaptureSourcesHook returns schema's option that stores the load's sources in *dst, a *schema.Sources, when
// the load starts.
var CaptureSourcesHook func(dst any) any

// CaptureReadHook returns schema's option that stores in *dst, a *map[location.SourceID][Read], each source the
// load parses or an import names.
var CaptureReadHook func(dst any) any

// ModuleRootHook returns schema's option that sets the load's module root to root. origin is one of
// diagnostic's ModuleRoot values.
var ModuleRootHook func(root, origin string) any

// WithImportsAllowedHook returns schema's option that, with false, refuses every import declaration with one
// E_IMPORT_NOT_ALLOWED at the first of them.
var WithImportsAllowedHook func(allowed bool) any

// CaptureSources calls [CaptureSourcesHook]. O is schema.Option and S is schema.Sources.
func CaptureSources[O, S any](dst *S) O {
	return CaptureSourcesHook(dst).(O) //nolint:errcheck // schema's hook returns the one Option type its caller names
}

// WithImportsAllowed calls [WithImportsAllowedHook]. O is schema.Option.
func WithImportsAllowed[O any](allowed bool) O {
	return WithImportsAllowedHook(allowed).(O) //nolint:errcheck // schema's hook returns the one Option type its caller names
}

// ModuleRoot calls [ModuleRootHook]. O is schema.Option.
func ModuleRoot[O any](root, origin string) O {
	return ModuleRootHook(root, origin).(O) //nolint:errcheck // schema's hook returns the one Option type its caller names
}

// Read is how a load reached one source: the host path it read the source from, "" for one with none, and
// each path an import named it by.
type Read struct {
	Host  string
	Paths []string
}

// CaptureRead calls [CaptureReadHook]. O is schema.Option and M is map[location.SourceID][Read].
func CaptureRead[O, M any](dst *M) O {
	return CaptureReadHook(dst).(O) //nolint:errcheck // schema's hook returns the one Option type its caller names
}
