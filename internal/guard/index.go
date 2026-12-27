package guard

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/observability"
)

const (
	// EnvGuardIndex controls the incremental directory index (enabled by default).
	// Set to "0", "false", "off", or "no" to fall back to full walks on every check.
	EnvGuardIndex = "CAGE_GUARD_INDEX"
	// EnvGuardVerify enables double-checking indexed hits against a full walk.
	EnvGuardVerify = "CAGE_GUARD_VERIFY"

	// Never trust a change time from the same tick as a scan, even at 2s resolution.
	racyThreshold         = 2 * time.Second
	maxIndexedRoots       = 32
	maxIndexedDirsPerRoot = 4096
	maxStampedDirs        = 2048
	maxIndexBytes         = 4 << 20
)

type platformStamp struct {
	dev, ino, nlink uint64
	ctimeNano       int64
}

type dirStamp struct {
	rel             string
	mode            os.FileMode
	size, mtimeNano int64
	platformStamp
}

func directoryStamp(r *os.Root, rel string) (dirStamp, bool) {
	fi, err := r.Lstat(rel)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return dirStamp{}, false
	}
	st := readPlatformStamp(r, rel, fi)
	return dirStamp{rel, fi.Mode(), fi.Size(), fi.ModTime().UnixNano(), st}, st.dev != 0 && st.ino != 0 && st.ctimeNano > 0
}

type dirIndexEntry struct {
	epoch       uint64
	maxScan     int
	windowsHost bool
	walkResult
	stamps []dirStamp
	bytes  int
}

func (e *dirIndexEntry) valid(r *os.Root, rel string, epoch uint64) bool {
	if e.epoch != epoch || e.maxScan != maxScan || e.windowsHost != windowsHost || len(e.stamps) == 0 {
		return false
	}
	var prefix string
	for i, expected := range e.stamps {
		if prefix != "" {
			var ok bool
			expected.rel, ok = strings.CutPrefix(expected.rel, prefix)
			if !ok {
				return false
			}
		}
		if current, ok := directoryStamp(r, expected.rel); !ok || current != expected {
			return false
		}
		// The remaining stamps are descendants. Resolve their common parent once.
		if prefix == "" && rel != "." && expected.rel == rel && i+1 < len(e.stamps) {
			sub, err := r.OpenRoot(rel)
			if err != nil {
				return false
			}
			defer sub.Close()
			r, prefix = sub, rel+"/"
		}
	}
	return true
}

type rootIndex struct {
	entries map[string]*dirIndexEntry
}

// IndexStats snapshots the directory index counters for one Guard instance.
type IndexStats struct {
	Hits         uint64
	Misses       uint64
	Fallbacks    uint64
	Mismatches   uint64
	HitRate      float64
	FallbackRate float64
}

func (g *Guard) indexEnabled() bool {
	if g.DisableIndex {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvGuardIndex))) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

func (g *Guard) verifyEnabled() bool {
	if g.VerifyHits {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvGuardVerify))) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

func (g *Guard) recordHit() {
	g.idxHits.Add(1)
	observability.RecordGuardIndexHit()
}

func (g *Guard) recordMiss() {
	g.idxMisses.Add(1)
	observability.RecordGuardIndexMiss()
}

func (g *Guard) recordFallback() {
	g.idxFallbacks.Add(1)
	observability.RecordGuardIndexFallback()
}

func (g *Guard) recordMismatch() {
	g.idxMismatches.Add(1)
	observability.RecordGuardIndexMismatch()
}

// Stats returns the hit, miss, fallback, and mismatch counts for this Guard.
func (g *Guard) Stats() IndexStats {
	hits := g.idxHits.Load()
	misses := g.idxMisses.Load()
	fallbacks := g.idxFallbacks.Load()
	mismatches := g.idxMismatches.Load()
	total := hits + misses + fallbacks
	var hitRate, fallbackRate float64
	if total > 0 {
		hitRate = float64(hits) / float64(total)
		fallbackRate = float64(fallbacks) / float64(total)
	}
	return IndexStats{
		Hits:         hits,
		Misses:       misses,
		Fallbacks:    fallbacks,
		Mismatches:   mismatches,
		HitRate:      hitRate,
		FallbackRate: fallbackRate,
	}
}

// ResetIndex drops all cached directory index entries for this Guard.
func (g *Guard) ResetIndex() {
	g.idxMu.Lock()
	g.idx = nil
	g.idxBytes = 0
	g.idxMu.Unlock()
}

func (g *Guard) lookupIndex(root, rel string) *dirIndexEntry {
	g.idxMu.RLock()
	defer g.idxMu.RUnlock()
	if ri := g.idx[root]; ri != nil {
		return ri.entries[rel]
	}
	return nil
}

func (g *Guard) storeIndex(root, rel string, entry *dirIndexEntry) {
	g.idxMu.Lock()
	defer g.idxMu.Unlock()
	ri := g.idx[root]
	if ri != nil {
		if old := ri.entries[rel]; old != nil {
			g.idxBytes -= old.bytes
			delete(ri.entries, rel)
		}
	}
	if entry == nil {
		return
	}
	if g.idxBytes+entry.bytes > maxIndexBytes || (ri == nil && len(g.idx) >= maxIndexedRoots) ||
		(ri != nil && len(ri.entries) >= maxIndexedDirsPerRoot) {
		g.idx, g.idxBytes, ri = nil, 0, nil
	}
	if ri == nil {
		if g.idx == nil {
			g.idx = make(map[string]*rootIndex)
		}
		ri = &rootIndex{entries: make(map[string]*dirIndexEntry)}
		g.idx[root] = ri
	}
	ri.entries[rel] = entry
	g.idxBytes += entry.bytes
}

func unchecked(rel string) hit {
	return hit{"an unchecked folder", kindUnchecked, "u:" + rel}
}

// Allow runs before a mutation. Revalidate what actually changed, including host
// edits, using the same rooted handle for metadata and any subsequent full walk.
func (g *Guard) holds(root, rel string, rules *ruleSet) (hit, bool) {
	useIndex := g.indexEnabled()
	if !fs.ValidPath(rel) || (windowsHost && strings.Contains(rel, "\\")) {
		if useIndex {
			g.recordFallback()
		}
		return unchecked(rel), true
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		if useIndex {
			g.recordFallback()
		}
		return unchecked(rel), true
	}
	defer r.Close()
	var prev *dirIndexEntry
	if useIndex {
		prev = g.lookupIndex(root, rel)
	}
	if prev != nil && prev.valid(r, rel, rules.epoch) {
		consistent := prev.consistent(rules, rel)
		if !consistent || g.verifyEnabled() {
			actual := rules.walk(r, rel, nil).found
			if !consistent || actual != prev.found {
				g.recordMismatch()
				g.recordFallback()
				g.ResetIndex()
				if g.Tell != nil {
					g.Tell("agent-vm: "+g.VM, fmt.Sprintf("Guard index mismatch on %s in %s; cleared index and used full scan.", shown(rel), root))
				}
				return actual, actual.rule != ""
			}
		}
		g.recordHit()
		return prev.found, prev.found.rule != ""
	}

	fi, err := r.Lstat(rel)
	if err != nil || !fi.IsDir() {
		// Creating a new name or moving a file needs no subtree scan.
		uncertain := err != nil && !errors.Is(err, os.ErrNotExist)
		if useIndex && (prev != nil || uncertain) {
			g.storeIndex(root, rel, nil)
			g.recordFallback()
		}
		if uncertain {
			return unchecked(rel), true
		}
		return hit{}, false
	}
	if !useIndex {
		h := rules.walk(r, rel, nil).found
		return h, h.rule != ""
	}
	h, next := rules.scan(r, root, rel)
	if prev != nil || next == nil {
		g.recordFallback()
	} else {
		g.recordMiss()
	}
	g.storeIndex(root, rel, next)
	return h, h.rule != ""
}

func (rules *ruleSet) scan(r *os.Root, root, rel string) (hit, *dirIndexEntry) {
	f, err := r.Open(".")
	if err != nil {
		return rules.walk(r, rel, nil).found, nil
	}
	ok := indexableVolume(f)
	f.Close()
	if !ok {
		return rules.walk(r, rel, nil).found, nil
	}

	cutoff := time.Now().Add(-racyThreshold).UnixNano()
	e := &dirIndexEntry{epoch: rules.epoch, maxScan: maxScan, windowsHost: windowsHost}
	// Include the path strings as well as a conservative allowance for maps and slice capacity.
	e.bytes = 384 + len(root) + len(rel)
	add := func(p string) {
		if e == nil {
			return
		}
		stamp, ok := directoryStamp(r, p)
		if !ok || stamp.ctimeNano >= cutoff || len(e.stamps) >= maxStampedDirs ||
			(len(e.stamps) > 0 && stamp.dev != e.stamps[0].dev) {
			e = nil
			return
		}
		e.stamps = append(e.stamps, stamp)
		e.bytes += len(p)
	}
	add(".")
	if rel != "." {
		for i := range rel {
			if rel[i] == '/' {
				add(rel[:i])
			}
		}
		add(rel)
	}
	result := rules.walk(r, rel, add)
	if e == nil || result.found.kind == kindUnchecked {
		return result.found, nil
	}
	e.walkResult = result
	e.bytes += 96*cap(e.stamps) + len(e.found.key) + len(e.found.rule) + len(e.matched)
	if e.bytes > maxIndexBytes {
		return result.found, nil
	}
	return result.found, e
}

type walkResult struct {
	found   hit
	seen    int
	matched string
}

func tooBig(rel string) hit {
	return hit{fmt.Sprintf("a folder with more than %d entries", maxScan), kindTooBig, "b:" + strings.Join(foldAll(rel), "/")}
}

func inside(rel, rule string) hit {
	return hit{rule, kindInside, "i:" + strings.Join(foldAll(rel), "/")}
}

// Check the conclusion against what stopped the scan, even without VerifyHits.
func (w walkResult) consistent(rules *ruleSet, rel string) bool {
	if w.seen > maxScan {
		return w.seen == maxScan+1 && w.matched == "" && w.found == tooBig(rel)
	}
	if w.matched == "" {
		return w.found == (hit{})
	}
	m, ok := rules.match(w.matched, false)
	return ok && w.found == inside(rel, m.rule)
}

// The full walk is also the reference for verification and the index-off switch.
func (rules *ruleSet) walk(r *os.Root, rel string, add func(string)) walkResult {
	var result walkResult
	err := fs.WalkDir(r.FS(), rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == rel {
			if !d.IsDir() {
				return fs.ErrInvalid
			}
			return nil
		}
		if result.seen++; result.seen > maxScan {
			result.found = tooBig(rel)
			return fs.SkipAll
		}
		if m, ok := rules.match(p, false); ok {
			result.matched = p
			result.found = inside(rel, m.rule)
			return fs.SkipAll
		}
		if d.IsDir() && add != nil {
			add(p)
		}
		return nil
	})
	if err != nil {
		result.found = unchecked(rel)
	}
	return result
}
