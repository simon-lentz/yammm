// Package buildversion resolves the version a binary reports. A binary built by "go install module@version"
// gets no ldflags, so its version comes from the build info.
package buildversion

import "runtime/debug"

// Resolve returns the ldflags value when one was injected, else the main module's version from the build
// info, else "dev".
func Resolve(ldflags string) string {
	bi, ok := debug.ReadBuildInfo()
	return resolve(ldflags, bi, ok)
}

// resolve is [Resolve] over a given build info. "(devel)" and an empty version say no more than "dev", so
// they resolve to "dev".
func resolve(ldflags string, bi *debug.BuildInfo, ok bool) string {
	if ldflags != "" && ldflags != "dev" {
		return ldflags
	}
	if !ok || bi == nil {
		return "dev"
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	return "dev"
}
