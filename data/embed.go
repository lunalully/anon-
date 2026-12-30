// Package data embeds versioned, attributed public datasets so ANON builds are
// reproducible and do not need to download probe manifests at runtime.
package data

import _ "embed"

// SherlockSitesJSON is an unmodified snapshot of Sherlock's site manifest
// (sherlock_project/resources/data.json) from the Sherlock project, used under
// the MIT License. See LICENSE-SHERLOCK.txt and SNAPSHOT.md in this directory.
//
//go:embed sherlock-sites.json
var SherlockSitesJSON []byte

const (
	// SherlockCommit is the upstream commit from which the manifest was taken.
	SherlockCommit = "12ee1892a174d26a97718151e79139ed4e2654be"
	// SherlockSnapshotDate is the UTC date of the pinned upstream commit.
	SherlockSnapshotDate = "2026-12-26"
	// SherlockUpstream is the source repository URL.
	SherlockUpstream = "https://github.com/sherlock-project/sherlock"
)
