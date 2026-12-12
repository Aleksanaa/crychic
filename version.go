// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package crychic

import (
	_ "embed"
	"runtime/debug"
	"strings"
)

const (
	repoURL        = "https://github.com/crychic-dev/crychic"
	shortCommitLen = 7
)

//go:embed VERSION
var rawVersion string

//go:embed LICENSE
var rawLicense string

//go:embed go.mod
var GoMod string

// Version is the application version loaded from VERSION.
var Version = strings.TrimSpace(rawVersion)

// License is the full AGPL-3.0-or-later license text loaded from LICENSE.
var License = strings.TrimSpace(rawLicense)

// LicenseSPDX is the SPDX identifier for Crychic's license.
const LicenseSPDX = "AGPL-3.0-or-later"

// buildCommit may be injected at link time via -ldflags -X crychic.buildCommit=...
// when .git is absent from the build source (such as Nix sandbox builds).
var buildCommit string

// Commit is the short git revision of the build, suffixed with "-dirty" when
// the working tree had uncommitted changes, or "" if unavailable.
var Commit = resolveCommit(buildCommit, debug.ReadBuildInfo)

// CommitURL returns the GitHub commit URL for a clean commit hash, or "" when
// commit is empty, dirty, or not a hex revision.
func CommitURL(commit string) string {
	commit = strings.TrimSpace(commit)
	if commit == "" || strings.HasSuffix(commit, "-dirty") || !isHexRevision(commit) {
		return ""
	}
	return repoURL + "/commit/" + commit
}

func resolveCommit(injected string, readBuildInfo func() (*debug.BuildInfo, bool)) string {
	if c := formatCommitString(injected); c != "" {
		return c
	}
	if readBuildInfo == nil {
		return ""
	}
	info, ok := readBuildInfo()
	if !ok || info == nil {
		return ""
	}
	var rev string
	var modified bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	return formatCommit(rev, modified)
}

func formatCommitString(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	rev, dirty := strings.CutSuffix(s, "-dirty")
	return formatCommit(rev, dirty)
}

func formatCommit(rev string, dirty bool) string {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return ""
	}
	if len(rev) > shortCommitLen {
		rev = rev[:shortCommitLen]
	}
	if dirty {
		return rev + "-dirty"
	}
	return rev
}

func isHexRevision(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
