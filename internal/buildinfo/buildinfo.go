// Package buildinfo exposes the version, commit and build time of the running binary.
//
// Release builds inject the values with
//
//	-ldflags "-X github.com/Toshik1978/tonesmith/internal/buildinfo.Version=1.2.3 ..."
//
// Values that were not injected fall back to the VCS data Go embeds in the binary.
package buildinfo

import (
	"cmp"
	"runtime/debug"
)

const (
	defaultVersion   = "dev"
	defaultCommit    = "unknown"
	defaultBuildTime = "unknown"
)

// Version, Commit and BuildTime are set at link time with -ldflags -X, which can only
// target package-level string variables. Read them through Get, never directly.
//
//nolint:gochecknoglobals // link-time injection requires package-level variables.
var (
	Version   = defaultVersion
	Commit    = defaultCommit
	BuildTime = defaultBuildTime
)

// Info describes a build of the binary.
type Info struct {
	Version   string
	Commit    string
	BuildTime string
}

// Get returns the build info of the running binary.
func Get() Info {
	vcs, _ := debug.ReadBuildInfo() // nil when the binary carries no build information

	return Resolve(Info{Version: Version, Commit: Commit, BuildTime: BuildTime}, vcs)
}

// Resolve fills in every field of injected that still holds its default (or is empty)
// from the VCS data in vcs, which may be nil, and from the defaults when that has none.
func Resolve(injected Info, vcs *debug.BuildInfo) Info {
	info := Info{
		Version:   cmp.Or(injected.Version, defaultVersion),
		Commit:    cmp.Or(injected.Commit, defaultCommit),
		BuildTime: cmp.Or(injected.BuildTime, defaultBuildTime),
	}

	if vcs == nil {
		return info
	}

	if info.Version == defaultVersion && vcs.Main.Version != "(devel)" {
		info.Version = cmp.Or(vcs.Main.Version, info.Version)
	}

	if info.Commit == defaultCommit {
		info.Commit = vcsCommit(vcs, info.Commit)
	}

	if info.BuildTime == defaultBuildTime {
		info.BuildTime = cmp.Or(setting(vcs, "vcs.time"), info.BuildTime)
	}

	return info
}

func vcsCommit(vcs *debug.BuildInfo, fallback string) string {
	revision := setting(vcs, "vcs.revision")
	if revision == "" {
		return fallback
	}

	if setting(vcs, "vcs.modified") == "true" {
		return revision + "-dirty"
	}

	return revision
}

func setting(vcs *debug.BuildInfo, key string) string {
	for _, s := range vcs.Settings {
		if s.Key == key {
			return s.Value
		}
	}

	return ""
}
