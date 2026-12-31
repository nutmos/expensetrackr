package main

import "runtime/debug"

// revision is the commit the server was built from, set by the Dockerfile:
// -ldflags "-X main.revision=<commit>".
var revision string

// buildCommit returns set if the build gave one, else the commit Go recorded
// from the git checkout it built in (vcs.revision), else "" (which the API
// reports as "unknown").
func buildCommit(set string, read func() (*debug.BuildInfo, bool)) string {
	if set != "" {
		return set
	}
	if info, ok := read(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return ""
}
