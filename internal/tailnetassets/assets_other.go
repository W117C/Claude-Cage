//go:build !amd64 && !arm64

package tailnetassets

import "embed"

// No Tailscale guest program is embedded for other build targets. Linux
// reports the missing component.
var payload embed.FS
