// Package version reports the version of mimik8s.
package version

import "runtime/debug"

// version is set at build time with
// -ldflags "-X github.com/pviossat/mimik8s/pkg/internal/version.version=<version>".
var version = ""

func String() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
