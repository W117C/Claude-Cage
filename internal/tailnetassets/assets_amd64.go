//go:build amd64

package tailnetassets

import "embed"

// Only the amd64 program is embedded in an amd64 build. The pattern also
// matches the directory's README, so a checkout before `make tailnet-assets`
// still compiles and Linux reports the missing program at runtime.
//
//go:embed assets/amd64/*
var payload embed.FS
