package main

import (
	"runtime/debug"
	"testing"
)

func TestBuildCommit(t *testing.T) {
	read := func(info *debug.BuildInfo) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) { return info, info != nil }
	}
	vcs := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs", Value: "git"}, {Key: "vcs.revision", Value: "from-git"}}}
	dirty := &debug.BuildInfo{Settings: append(vcs.Settings[:2:2], debug.BuildSetting{Key: "vcs.modified", Value: "true"})}
	clean := &debug.BuildInfo{Settings: append(vcs.Settings[:2:2], debug.BuildSetting{Key: "vcs.modified", Value: "false"})}
	for _, tc := range []struct {
		name, set string
		info      *debug.BuildInfo
		want      string
	}{
		{"set by the build", "from-arg", vcs, "from-arg"},
		{"git checkout", "", vcs, "from-git"},
		{"unchanged checkout", "", clean, "from-git"},
		{"changed checkout", "", dirty, "from-git-dirty"},
		{"no vcs settings", "", &debug.BuildInfo{}, ""},
		{"no build info", "", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildCommit(tc.set, read(tc.info)); got != tc.want {
				t.Errorf("%q, want %q", got, tc.want)
			}
		})
	}
}
