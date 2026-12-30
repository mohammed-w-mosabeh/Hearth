// Package version reports a helper binary's version.
package version

import "runtime/debug"

// Of returns build (set by make through -ldflags) or, for a plain go
// build, the module version and commit.
func Of(build string) string {
	if build != "" {
		return build
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		v := bi.Main.Version
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 12 {
				v += " (" + s.Value[:12] + ")"
			}
		}
		return v
	}
	return "unknown"
}
