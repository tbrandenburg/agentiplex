// Package buildversion reports the version of the running executable.
package buildversion

import "runtime/debug"

// release is set by the linker for release builds.
var release string

// Version returns the release tag, Go module version, or a development marker.
func Version() string {
	if release != "" {
		return release
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
