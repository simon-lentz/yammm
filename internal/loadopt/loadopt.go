// Package loadopt carries the schema load options that only this module's own
// programs pass: the command line keeps a failed load's sources to render its
// excerpts, and the language server refuses imports in an isolated block,
// writes each source's URI from the host path it was read from, and gives the
// load the module root moduleroot.Resolve found with that root's origin. No
// consumer outside the module needs any of them, so none is public API.
//
// The schema package sets each hook in its init, and a caller that imports
// schema to load with the option has run that init.
//
// # Dependencies
//
//	internal/loadopt  ──imports──▶  (stdlib only)
//
// loadopt imports nothing of this module, so schema can import it.
package loadopt

// CaptureSourcesHook returns schema's option that stores the load's sources in
// *dst, a *schema.Sources, when the load starts. It returns a schema.Option as
// any because this package cannot name it.
var CaptureSourcesHook func(dst any) any

// CaptureHostPathsHook returns schema's option that stores in *dst, a
// *map[location.SourceID]string, the host path of every file-backed source the
// load read or was given. It returns a schema.Option as any.
var CaptureHostPathsHook func(dst any) any

// ModuleRootHook returns schema's option that sets the load's module root to
// root, found with the origin origin, one of diag's ModuleRoot values. It
// returns a schema.Option as any.
var ModuleRootHook func(root, origin string) any

// WithImportsAllowedHook returns schema's option that, with false, refuses
// every import declaration with one E_IMPORT_NOT_ALLOWED at the first of
// them. It returns a schema.Option as any.
var WithImportsAllowedHook func(allowed bool) any

// CaptureSources calls [CaptureSourcesHook]. O is schema.Option and S is
// schema.Sources at every call site.
func CaptureSources[O, S any](dst *S) O {
	return CaptureSourcesHook(dst).(O) //nolint:errcheck // schema's hook returns the one Option type its caller names
}

// WithImportsAllowed calls [WithImportsAllowedHook]. O is schema.Option at
// every call site.
func WithImportsAllowed[O any](allowed bool) O {
	return WithImportsAllowedHook(allowed).(O) //nolint:errcheck // schema's hook returns the one Option type its caller names
}

// ModuleRoot calls [ModuleRootHook]. O is schema.Option at every call site.
func ModuleRoot[O any](root, origin string) O {
	return ModuleRootHook(root, origin).(O) //nolint:errcheck // schema's hook returns the one Option type its caller names
}

// CaptureHostPaths calls [CaptureHostPathsHook]. O is schema.Option and M is
// map[location.SourceID]string at every call site.
func CaptureHostPaths[O, M any](dst *M) O {
	return CaptureHostPathsHook(dst).(O) //nolint:errcheck // schema's hook returns the one Option type its caller names
}
