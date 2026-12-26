//go:build arm64

package tailnetassets

import "embed"

// Only the arm64 program is embedded in an arm64 build. The pattern also
// matches the directory's README, so a checkout before `make tailnet-assets`
// still compiles and Linux reports the missing program at runtime.
//
//go:embed assets/arm64/*
var payload embed.FS
