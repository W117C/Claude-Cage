package guard

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

	// racyThreshold guards against same-tick updates on coarse filesystems
	// (such as Linux 4ms CLOCK_REALTIME_COARSE timestamps).
	racyThreshold         = 20 * time.Millisecond
	maxIndexedRoots       = 32
	maxIndexedDirsPerRoot = 4096
	maxStampedDirs        = 512
)

type fileStamp struct {
	mode      os.FileMode
	size      int64
	mtimeNano int64
	extra     platformStamp
}

func makeFileStamp(fi os.FileInfo) (fileStamp, int64) {
	mt := fi.ModTime().UnixNano()
	extra, ct := readPlatformStamp(fi)
	maxT := mt
	if ct > maxT {
		maxT = ct
	}
	return fileStamp{
		mode:      fi.Mode(),
		size:      fi.Size(),
		mtimeNano: mt,
		extra:     extra,
	}, maxT
}

type dirStamp struct {
	rel   string // "" means the share root itself; otherwise slash-separated path under root
	stamp fileStamp
}

type dirIndexEntry struct {
	epoch       uint64
	maxScan     int
	windowsHost bool
	hasHit      bool
	rule        string
	kind        kind
	seen        int
	racy        bool
	stamps      []dirStamp
}

func (e *dirIndexEntry) toHit(rel string) (hit, bool) {
	if !e.hasHit {
		return hit{}, false
	}
	if e.kind == kindTooBig {
		return hit{e.rule, kindTooBig, "b:" + strings.Join(foldAll(rel), "/")}, true
	}
	return hit{e.rule, kindInside, "i:" + strings.Join(foldAll(rel), "/")}, true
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
	g.idxMu.Unlock()
}

// ReloadRules recompiles g.Paths and bumps the rule epoch so stale index
// entries fall back to full scans on their next lookup.
func (g *Guard) ReloadRules() {
	g.rulesMu.Lock()
	g.rules = compileRules(g.Paths)
	g.rulesLoaded = true
	g.ruleEpoch.Add(1)
	g.rulesMu.Unlock()
}

func validateStamps(root string, stamps []dirStamp) bool {
	if len(stamps) == 0 {
		return false
	}
	for _, ds := range stamps {
		target := root
		if ds.rel != "" {
			target = filepath.Join(root, filepath.FromSlash(ds.rel))
		}
		fi, err := os.Lstat(target)
		if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
		cur, _ := makeFileStamp(fi)
		if cur != ds.stamp {
			return false
		}
	}
	return true
}

func (g *Guard) lookupIndex(root, rel string) (*dirIndexEntry, bool) {
	g.idxMu.RLock()
	ri := g.idx[root]
	if ri == nil {
		g.idxMu.RUnlock()
		return nil, false
	}
	entry, ok := ri.entries[rel]
	g.idxMu.RUnlock()
	return entry, ok
}

func (g *Guard) storeIndex(root, rel string, entry *dirIndexEntry) {
	if entry == nil {
		return
	}
	g.idxMu.Lock()
	defer g.idxMu.Unlock()
	if g.idx == nil {
		g.idx = map[string]*rootIndex{}
	}
	ri := g.idx[root]
	if ri == nil {
		if len(g.idx) >= maxIndexedRoots {
			for k := range g.idx {
				delete(g.idx, k)
				break
			}
		}
		ri = &rootIndex{entries: map[string]*dirIndexEntry{}}
		g.idx[root] = ri
	}
	if _, exists := ri.entries[rel]; !exists && len(ri.entries) >= maxIndexedDirsPerRoot {
		for k := range ri.entries {
			delete(ri.entries, k)
			break
		}
	}
	ri.entries[rel] = entry
}

func (g *Guard) holdsIndexed(root, rel string) (hit, bool) {
	if !g.indexEnabled() {
		return g.holdsWalk(root, rel)
	}
	_ = g.loadRules()
	epoch := g.ruleEpoch.Load()
	if !fs.ValidPath(rel) {
		g.recordFallback()
		return g.holdsWalk(root, rel)
	}
	if entry, existed := g.lookupIndex(root, rel); existed && entry != nil {
		if entry.epoch == epoch && entry.maxScan == maxScan && entry.windowsHost == windowsHost && !entry.racy && validateStamps(root, entry.stamps) {
			cachedHit, cachedOK := entry.toHit(rel)
			if g.verifyEnabled() {
				walkHit, walkOK := g.holdsWalk(root, rel)
				if cachedOK != walkOK || cachedHit != walkHit {
					g.recordMismatch()
					g.ResetIndex()
					if g.Tell != nil {
						g.Tell("agent-vm: "+g.VM, fmt.Sprintf("Guard index mismatch on %s in %s; rebuilt index and used full scan.", rel, root))
					}
					return walkHit, walkOK
				}
			}
			g.recordHit()
			return cachedHit, cachedOK
		}
		g.recordFallback()
	} else {
		g.recordMiss()
	}
	found, ok, newEntry := g.holdsScan(root, rel, epoch)
	if newEntry != nil {
		g.storeIndex(root, rel, newEntry)
	}
	return found, ok
}

func (g *Guard) holdsScan(root, rel string, epoch uint64) (hit, bool, *dirIndexEntry) {
	scanStart := time.Now()
	r, err := os.OpenRoot(root)
	if err != nil {
		return hit{}, false, nil
	}
	defer r.Close()

	indexable := true
	var stamps []dirStamp
	var maxStampTimeNano int64
	addStamp := func(stampRel string, fi os.FileInfo) {
		if !indexable {
			return
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() || len(stamps) >= maxStampedDirs {
			indexable = false
			return
		}
		st, maxT := makeFileStamp(fi)
		if maxT > maxStampTimeNano {
			maxStampTimeNano = maxT
		}
		stamps = append(stamps, dirStamp{rel: stampRel, stamp: st})
	}

	if rootFi, lerr := os.Lstat(root); lerr == nil && rootFi.IsDir() && rootFi.Mode()&os.ModeSymlink == 0 {
		addStamp("", rootFi)
	} else {
		indexable = false
	}

	if rel != "." && indexable {
		parts := strings.Split(rel, "/")
		for i := 1; i < len(parts); i++ {
			prefix := strings.Join(parts[:i], "/")
			pfi, perr := r.Lstat(prefix)
			if perr != nil || !pfi.IsDir() || pfi.Mode()&os.ModeSymlink != 0 {
				indexable = false
				break
			}
			addStamp(prefix, pfi)
		}
	}

	fi, err := r.Lstat(rel)
	if err != nil || !fi.IsDir() {
		return hit{}, false, nil
	}
	addStamp(rel, fi)

	var found hit
	seen := 0
	_ = fs.WalkDir(r.FS(), rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == rel {
			if err != nil {
				indexable = false
			}
			return nil
		}
		if seen++; seen > maxScan {
			found = hit{fmt.Sprintf("a folder with more than %d entries", maxScan), kindTooBig, "b:" + strings.Join(foldAll(rel), "/")}
			return fs.SkipAll
		}
		if m, ok := g.match(p, false); ok {
			found = hit{m.rule, kindInside, "i:" + strings.Join(foldAll(rel), "/")}
			return fs.SkipAll
		}
		if d.IsDir() && indexable {
			if len(stamps) >= maxStampedDirs {
				indexable = false
			} else if info, infoErr := d.Info(); infoErr == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				addStamp(p, info)
			} else {
				indexable = false
			}
		}
		return nil
	})
	if !indexable {
		return found, found.rule != "", nil
	}
	racy := scanStart.UnixNano()-maxStampTimeNano < int64(racyThreshold)
	entry := &dirIndexEntry{
		epoch:       epoch,
		maxScan:     maxScan,
		windowsHost: windowsHost,
		hasHit:      found.rule != "",
		rule:        found.rule,
		kind:        found.kind,
		seen:        seen,
		racy:        racy,
		stamps:      stamps,
	}
	return found, found.rule != "", entry
}

func (g *Guard) noteAllowedEntryMutation(root, rel string, guardedHit bool) {
	c := clean(rel)
	if c == "" {
		c = "."
	}
	g.idxMu.Lock()
	defer g.idxMu.Unlock()
	ri := g.idx[root]
	if ri == nil {
		return
	}
	if guardedHit {
		delete(ri.entries, ".")
		delete(ri.entries, c)
		if c != "." {
			parts := strings.Split(c, "/")
			for i := 1; i < len(parts); i++ {
				delete(ri.entries, strings.Join(parts[:i], "/"))
			}
			prefix := c + "/"
			for k := range ri.entries {
				if strings.HasPrefix(k, prefix) {
					delete(ri.entries, k)
				}
			}
		} else {
			clear(ri.entries)
		}
		return
	}
	delete(ri.entries, c)
	if c != "." {
		prefix := c + "/"
		for k := range ri.entries {
			if strings.HasPrefix(k, prefix) {
				delete(ri.entries, k)
			}
		}
		parts := strings.Split(c, "/")
		for i := 1; i < len(parts); i++ {
			anc := strings.Join(parts[:i], "/")
			if e := ri.entries[anc]; e != nil && !e.hasHit && e.seen >= maxScan-1 {
				delete(ri.entries, anc)
			}
		}
	}
	if e := ri.entries["."]; e != nil && !e.hasHit && e.seen >= maxScan-1 {
		delete(ri.entries, ".")
	}
}
