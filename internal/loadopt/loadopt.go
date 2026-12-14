// Package loadopt carries the schema load options that only this module's own programs pass. No consumer
// outside the module needs one, so none is public API.
//
// The schema package sets each hook in its init, and a caller that imports schema to load with the option has
// run that init. Each hook returns a schema.Option as any, since schema imports this package.
//
// # Dependencies
//
//	internal/loadopt  ──imports──▶  (stdlib only)
package loadopt

// CaptureSourcesHook returns schema's option that stores the load's sources in *dst, a *schema.Sources, when
// the load starts.
var CaptureSourcesHook func(dst any) any

// CaptureHostPathsHook returns schema's option that stores in *dst, a *map[location.SourceID]string, the host
// path of every file-backed source the load read or was given.
var CaptureHostPathsHook func(dst any) any

// ModuleRootHook returns schema's option that sets the load's module root to root. origin is one of diag's
// ModuleRoot values.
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

// CaptureHostPaths calls [CaptureHostPathsHook]. O is schema.Option and M is map[location.SourceID]string.
func CaptureHostPaths[O, M any](dst *M) O {
	return CaptureHostPathsHook(dst).(O) //nolint:errcheck // schema's hook returns the one Option type its caller names
}
