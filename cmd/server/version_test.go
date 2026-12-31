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
	for _, tc := range []struct {
		name, set string
		info      *debug.BuildInfo
		want      string
	}{
		{"set by the build", "from-arg", vcs, "from-arg"},
		{"git checkout", "", vcs, "from-git"},
		{"no vcs settings", "", &debug.BuildInfo{}, ""},
		{"no build info", "", nil, ""},
	} {
		if got := buildCommit(tc.set, read(tc.info)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
