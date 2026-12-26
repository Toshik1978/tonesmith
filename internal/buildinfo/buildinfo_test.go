package buildinfo_test

import (
	"runtime/debug"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
)

func vcsSettings(kv ...string) *debug.BuildInfo {
	info := &debug.BuildInfo{}
	for i := 0; i+1 < len(kv); i += 2 {
		info.Settings = append(info.Settings, debug.BuildSetting{Key: kv[i], Value: kv[i+1]})
	}

	return info
}

func TestResolve(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		injected buildinfo.Info
		vcs      *debug.BuildInfo
		want     buildinfo.Info
	}{
		{
			name:     "injected values win over vcs data",
			injected: buildinfo.Info{Version: "1.2.3", Commit: "abc123", BuildTime: "2026-01-02T03:04:05Z"},
			vcs:      vcsSettings("vcs.revision", "ffffff", "vcs.time", "2020-01-01T00:00:00Z"),
			want:     buildinfo.Info{Version: "1.2.3", Commit: "abc123", BuildTime: "2026-01-02T03:04:05Z"},
		},
		{
			name:     "nothing injected and no build info gives defaults",
			injected: buildinfo.Info{Version: "dev", Commit: "unknown", BuildTime: "unknown"},
			vcs:      nil,
			want:     buildinfo.Info{Version: "dev", Commit: "unknown", BuildTime: "unknown"},
		},
		{
			name:     "commit and time fall back to vcs settings",
			injected: buildinfo.Info{Version: "dev", Commit: "unknown", BuildTime: "unknown"},
			vcs:      vcsSettings("vcs.revision", "0123456789abcdef", "vcs.time", "2026-03-04T05:06:07Z"),
			want:     buildinfo.Info{Version: "dev", Commit: "0123456789abcdef", BuildTime: "2026-03-04T05:06:07Z"},
		},
		{
			name:     "modified working tree marks the commit dirty",
			injected: buildinfo.Info{Version: "dev", Commit: "unknown", BuildTime: "unknown"},
			vcs:      vcsSettings("vcs.revision", "0123456789abcdef", "vcs.modified", "true"),
			want:     buildinfo.Info{Version: "dev", Commit: "0123456789abcdef-dirty", BuildTime: "unknown"},
		},
		{
			name:     "module version falls back when not injected",
			injected: buildinfo.Info{Version: "dev", Commit: "unknown", BuildTime: "unknown"},
			vcs:      &debug.BuildInfo{Main: debug.Module{Version: "v0.4.0"}},
			want:     buildinfo.Info{Version: "v0.4.0", Commit: "unknown", BuildTime: "unknown"},
		},
		{
			name:     "devel module version is ignored",
			injected: buildinfo.Info{Version: "dev", Commit: "unknown", BuildTime: "unknown"},
			vcs:      &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}},
			want:     buildinfo.Info{Version: "dev", Commit: "unknown", BuildTime: "unknown"},
		},
		{
			name:     "empty injected values are treated as not injected",
			injected: buildinfo.Info{},
			vcs:      vcsSettings("vcs.revision", "abc"),
			want:     buildinfo.Info{Version: "dev", Commit: "abc", BuildTime: "unknown"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := buildinfo.Resolve(tt.injected, tt.vcs)
			if got != tt.want {
				t.Errorf("Resolve() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestGetIsNeverEmpty(t *testing.T) {
	t.Parallel()

	got := buildinfo.Get()
	if got.Version == "" || got.Commit == "" || got.BuildTime == "" {
		t.Errorf("Get() = %+v, want every field non-empty", got)
	}
}
