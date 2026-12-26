package paths

import (
	"os"

	"github.com/Lee-xeo/Claude-Cage/internal/fscount"
)

type pathResult struct {
	path string
	err  error
}

type infoResult struct {
	info os.FileInfo
	err  error
}

// Memo caches path resolutions and stat-family lookups for a single request.
// It is not safe for concurrent use and must never be shared across requests.
type Memo struct {
	resolved map[string]pathResult
	symlinks map[string]pathResult
	stats    map[string]infoResult
	lstats   map[string]infoResult
}

// NewMemo returns an empty request-scoped lookup cache.
func NewMemo() *Memo { return &Memo{} }

// Resolve returns the resolved physical path, caching the result in m.
func (m *Memo) Resolve(path string) (string, error) {
	if m == nil {
		return Resolve(path)
	}
	if got, ok := m.resolved[path]; ok {
		return got.path, got.err
	}
	real, err := Resolve(path)
	if m.resolved == nil {
		m.resolved = map[string]pathResult{}
	}
	m.resolved[path] = pathResult{path: real, err: err}
	return real, err
}

// EvalSymlinks evaluates symlinks on path, caching the result in m.
func (m *Memo) EvalSymlinks(path string) (string, error) {
	if m == nil {
		return fscount.EvalSymlinks(path)
	}
	if resolveIsEvalSymlinks {
		return m.Resolve(path)
	}
	if got, ok := m.symlinks[path]; ok {
		return got.path, got.err
	}
	real, err := fscount.EvalSymlinks(path)
	if m.symlinks == nil {
		m.symlinks = map[string]pathResult{}
	}
	m.symlinks[path] = pathResult{path: real, err: err}
	return real, err
}

// Stat returns os.Stat info for path, caching the result in m.
func (m *Memo) Stat(path string) (os.FileInfo, error) {
	if m == nil {
		return fscount.Stat(path)
	}
	if got, ok := m.stats[path]; ok {
		return got.info, got.err
	}
	info, err := fscount.Stat(path)
	if m.stats == nil {
		m.stats = map[string]infoResult{}
	}
	m.stats[path] = infoResult{info: info, err: err}
	return info, err
}

// Lstat returns os.Lstat info for path, caching the result in m.
func (m *Memo) Lstat(path string) (os.FileInfo, error) {
	if m == nil {
		return fscount.Lstat(path)
	}
	if got, ok := m.lstats[path]; ok {
		return got.info, got.err
	}
	info, err := fscount.Lstat(path)
	if m.lstats == nil {
		m.lstats = map[string]infoResult{}
	}
	m.lstats[path] = infoResult{info: info, err: err}
	return info, err
}
