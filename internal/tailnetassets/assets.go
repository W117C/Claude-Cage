// Package tailnetassets carries the Tailscale guest program of the architecture
// a Cage binary was built for.
//
// A build embeds one architecture only: a Cage environment's guest always has
// the same architecture as its host binary (Lima refuses a non-native guest),
// so a payload of the other architecture would never be installed. The payload
// is chosen when the binary is built (Go's GOARCH target), not from the
// machine running the build.
package tailnetassets

import (
	"io/fs"
	"runtime"
)

// targetArch is the guest architecture this build serves. GOARCH is the build
// target, so a cross-built binary carries the payload of the system it will
// run on, not of the build machine.
const targetArch = runtime.GOARCH

// Arch reports the one guest architecture this build can install Tailscale on.
func Arch() string { return targetArch }

// Linux returns the compressed Tailscale program for a Linux guest of arch.
// A build embeds only its target architecture; any other arch is reported as
// missing, the same way a build without the generated program is.
func Linux(arch string) (fs.File, error) {
	if arch != targetArch {
		return nil, &fs.PathError{Op: "open", Path: "assets/" + arch + "/cage-tailnet-linux-" + arch + ".gz", Err: fs.ErrNotExist}
	}
	return payload.Open("assets/" + arch + "/cage-tailnet-linux-" + arch + ".gz")
}
