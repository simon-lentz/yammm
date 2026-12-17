package main

import "runtime/debug"

// resolveVersion returns the ldflags value when one was injected, else the main module's version from the build
// info, else "dev". A binary built by "go install module@version" gets no ldflags.
func resolveVersion(ldflags string) string {
	bi, ok := debug.ReadBuildInfo()
	return versionFrom(ldflags, bi, ok)
}

// versionFrom is [resolveVersion] over a given build info. "(devel)" and an empty version say no more than "dev", so
// they resolve to "dev".
func versionFrom(ldflags string, bi *debug.BuildInfo, ok bool) string {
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
