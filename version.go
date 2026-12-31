package main

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var defaultRelease string

// Set by scripts/version.sh for builds with version overrides.
var buildRelease string

func (a *App) ClientVersion() string {
	release := buildRelease
	if release == "" {
		release = strings.TrimSpace(defaultRelease)
	}
	version, build, _ := strings.Cut(release, "+")
	return version + " (" + build + ")"
}
