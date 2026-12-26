//go:build !windows

package paths

import "github.com/Lee-xeo/Claude-Cage/internal/fscount"

const resolveIsEvalSymlinks = true

// Resolve returns the physical path using the platform's native separators.
func Resolve(path string) (string, error) { return fscount.EvalSymlinks(path) }
