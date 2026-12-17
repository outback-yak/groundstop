package version

import (
	"runtime/debug"
	"testing"
)

func TestFromBuildInfo(t *testing.T) {
	vcs := func(rev, modified string) []debug.BuildSetting {
		return []debug.BuildSetting{{Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: modified}}
	}
	const rev = "2e5fa88c068daa9b906d0664a43f6020d595673c"
	cases := []struct {
		name     string
		main     string
		settings []debug.BuildSetting
		want     string
	}{
		{"local build, clean", "(devel)", vcs(rev, "false"), "0.1.0-dev+2e5fa88c068d"},
		{"local build, uncommitted changes", "(devel)", vcs(rev, "true"), "0.1.0-dev+2e5fa88c068d.dirty"},
		{"no version control", "(devel)", nil, "0.1.0-dev"},
		{"go install of a tag", "v1.2.3", nil, "1.2.3"},
		{"go install of a pre-release tag", "v1.2.3-rc1", nil, "1.2.3-rc1"},
		{"newer Go stamps a tag build", "v1.2.3+dirty", vcs(rev, "true"), "1.2.3+dirty"},
		{"newer Go stamps a pseudo-version", "v0.0.0-20261122114148-2e5fa88c068d+dirty", vcs(rev, "true"), "0.1.0-dev+2e5fa88c068d.dirty"},
		{"pseudo-version after a tag", "v1.2.4-0.20261122114148-2e5fa88c068d", vcs(rev, "false"), "0.1.0-dev+2e5fa88c068d"},
	}
	for _, c := range cases {
		info := &debug.BuildInfo{Main: debug.Module{Version: c.main}, Settings: c.settings}
		if got := fromBuildInfo(info); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
