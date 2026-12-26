// Package fscount counts the filesystem lookups a code path makes, so a
// benchmark can report "how many times does one poll touch the disk" next to
// ns/op. Counting is dormant until a test turns it on: with it off every
// wrapped call costs one atomic load, and nothing else changes.
//
// The counters cover the call sites that sit on the workbench status path:
// resolving the environment directory, the Lima instance name and the guest
// installation record. They are an entry-point count, not a raw syscall
// count — one filepath.EvalSymlinks can issue several lstat calls, and is
// counted once.
package fscount

import (
	"os"
	"path/filepath"
	"sync/atomic"
)

var (
	active      atomic.Bool
	stats       atomic.Int64
	reads       atomic.Int64
	defaultDirs atomic.Int64
)

// Start resets the counters and begins counting.
func Start() {
	stats.Store(0)
	reads.Store(0)
	defaultDirs.Store(0)
	active.Store(true)
}

// Stop ends a counting window. The totals stay readable until the next Start.
func Stop() { active.Store(false) }

// Stats is the number of stat-family lookups (Stat, Lstat, EvalSymlinks).
func Stats() int64 { return stats.Load() }

// Reads is the number of ReadFile and ReadDir calls.
func Reads() int64 { return reads.Load() }

// DefaultEnvDir is the number of DefaultEnvironmentDir calls.
func DefaultEnvDir() int64 { return defaultDirs.Load() }

func noteStat() {
	if active.Load() {
		stats.Add(1)
	}
}

func noteRead() {
	if active.Load() {
		reads.Add(1)
	}
}

// Stat wraps os.Stat for the instrumented call sites.
func Stat(name string) (os.FileInfo, error) {
	noteStat()
	return os.Stat(name)
}

// Lstat wraps os.Lstat for the instrumented call sites.
func Lstat(name string) (os.FileInfo, error) {
	noteStat()
	return os.Lstat(name)
}

// EvalSymlinks wraps filepath.EvalSymlinks for the instrumented call sites.
func EvalSymlinks(path string) (string, error) {
	noteStat()
	return filepath.EvalSymlinks(path)
}

// ReadFile wraps os.ReadFile for the instrumented call sites.
func ReadFile(name string) ([]byte, error) {
	noteRead()
	return os.ReadFile(name)
}

// ReadDir wraps os.ReadDir for the instrumented call sites.
func ReadDir(name string) ([]os.DirEntry, error) {
	noteRead()
	return os.ReadDir(name)
}

// CountDefaultEnvironmentDir records one DefaultEnvironmentDir call.
func CountDefaultEnvironmentDir() {
	if active.Load() {
		defaultDirs.Add(1)
	}
}
