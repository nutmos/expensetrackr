package main

import "runtime/debug"

// revision is the commit the server was built from, set by the Dockerfile:
// -ldflags "-X main.revision=<commit>".
var revision string

// buildCommit returns set if the build gave one, else the commit Go recorded
// from the git checkout it built in ("-dirty" if that had changes), else "" (which the API
// reports as "unknown").
func buildCommit(set string, read func() (*debug.BuildInfo, bool)) string {
	if set != "" {
		return set
	}
	if info, ok := read(); ok {
		var commit, dirty string
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision":
				commit = s.Value
			case s.Key == "vcs.modified" && s.Value == "true":
				dirty = "-dirty"
			}
		}
		if commit != "" {
			return commit + dirty
		}
	}
	return ""
}
