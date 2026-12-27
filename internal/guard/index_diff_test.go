package guard

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

type diffCapture struct {
	allow bool
	asked []string
	told  []string
}

func newPairGuards(t *testing.T, list string) (indexed *Guard, reference *Guard, idxCap *diffCapture, refCap *diffCapture) {
	t.Helper()
	dir := t.TempDir()
	if list != "" {
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte(list), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	indexed, err = Load(dir, "diff-vm")
	if err != nil {
		t.Fatal(err)
	}
	reference, err = Load(dir, "diff-vm")
	if err != nil {
		t.Fatal(err)
	}
	indexed.VerifyHits = true
	reference.DisableIndex = true

	idxCap = &diffCapture{}
	refCap = &diffCapture{}
	indexed.Ask = func(_ context.Context, _, msg string) (bool, bool) {
		idxCap.asked = append(idxCap.asked, msg)
		return idxCap.allow, true
	}
	indexed.Tell = func(_, msg string) {
		idxCap.told = append(idxCap.told, msg)
	}
	reference.Ask = func(_ context.Context, _, msg string) (bool, bool) {
		refCap.asked = append(refCap.asked, msg)
		return refCap.allow, true
	}
	reference.Tell = func(_, msg string) {
		refCap.told = append(refCap.told, msg)
	}
	return indexed, reference, idxCap, refCap
}

func assertPairAllow(t *testing.T, label string, indexed, reference *Guard, idxCap, refCap *diffCapture, root, rel string, entry, ans bool) {
	t.Helper()
	idxCap.allow = ans
	refCap.allow = ans
	idxCap.asked, idxCap.told = nil, nil
	refCap.asked, refCap.told = nil, nil

	gotIdx := indexed.Allow(root, rel, entry)
	gotRef := reference.Allow(root, rel, entry)
	if gotIdx != gotRef {
		t.Fatalf("%s (%s entry=%t): indexed=%t reference=%t", label, rel, entry, gotIdx, gotRef)
	}
	if !slices.Equal(idxCap.asked, refCap.asked) {
		t.Fatalf("%s (%s entry=%t): asked mismatch\nindexed:   %q\nreference: %q", label, rel, entry, idxCap.asked, refCap.asked)
	}
	if !slices.Equal(idxCap.told, refCap.told) {
		t.Fatalf("%s (%s entry=%t): told mismatch\nindexed:   %q\nreference: %q", label, rel, entry, idxCap.told, refCap.told)
	}
}

func TestGuardDifferentialEquivalenceSyntheticAndMutations(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	outside := t.TempDir()
	must(os.MkdirAll(filepath.Join(root, "clean", "sub"), 0o755))
	must(os.WriteFile(filepath.Join(root, "clean", "sub", "main.go"), []byte("package main"), 0o644))
	must(os.MkdirAll(filepath.Join(root, "nested", "deep", "cfg"), 0o755))
	must(os.WriteFile(filepath.Join(root, "nested", "deep", "cfg", ".ENVRC"), []byte("export A=1"), 0o644))
	must(os.MkdirAll(filepath.Join(root, "unicode"), 0o755))
	must(os.WriteFile(filepath.Join(root, "unicode", ".env\u200brc"), []byte("x"), 0o644))
	must(os.MkdirAll(filepath.Join(root, "big"), 0o755))
	for i := 0; i < 6; i++ {
		must(os.WriteFile(filepath.Join(root, "big", fmt.Sprintf("f%d", i)), nil, 0o644))
	}
	must(os.MkdirAll(filepath.Join(root, "big", "a"), 0o755))
	must(os.WriteFile(filepath.Join(root, "big", "a", ".envrc"), nil, 0o644))
	// Symlink pointing outside root containing a guarded filename.
	must(os.WriteFile(filepath.Join(outside, ".envrc"), []byte("outside"), 0o644))
	must(os.MkdirAll(filepath.Join(root, "linkholder"), 0o755))
	must(os.Symlink(outside, filepath.Join(root, "linkholder", "out")))
	must(os.MkdirAll(filepath.Join(root, "linkname"), 0o755))
	must(os.Symlink(filepath.Join(outside, ".envrc"), filepath.Join(root, "linkname", ".envrc")))

	// Age directories past racyThreshold (os.Chtimes updates mtime only; sleep
	// lets ctime clear the 20ms racy window on APFS/Linux too).
	oldTime := time.Now().Add(-time.Second)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chtimes(p, oldTime, oldTime)
		}
		return nil
	})
	time.Sleep(25 * time.Millisecond)

	indexed, reference, idxCap, refCap := newPairGuards(t, "")
	for _, tc := range []struct {
		rel   string
		entry bool
	}{
		{"clean", true},
		{"clean", false},
		{"clean/sub", true},
		{"nested", true},
		{"nested/deep", true},
		{"nested/deep/cfg/.ENVRC", false},
		{"unicode", true},
		{"linkholder", true},
		{"linkname", true},
		{"missing/dir", true},
	} {
		assertPairAllow(t, "initial", indexed, reference, idxCap, refCap, root, tc.rel, tc.entry, false)
	}
	// Repeat on a refused guarded dir ("nested") — noteAllowedEntryMutation
	// intentionally evicts allowed entry=true dirs like "clean" — and also
	// verify direct holds() hit on "clean".
	assertPairAllow(t, "repeat-nested", indexed, reference, idxCap, refCap, root, "nested", true, false)
	if _, ok := indexed.holds(root, "clean"); ok {
		t.Fatalf("clean unexpectedly matched")
	}
	if indexed.Stats().Hits == 0 {
		t.Fatalf("expected steady-state index hit, stats=%+v", indexed.Stats())
	}

	// Immediate 0ms mutation inside a previously clean nested directory.
	mutFile := filepath.Join(root, "clean", "sub", ".envrc")
	must(os.WriteFile(mutFile, []byte("export PWN=1"), 0o644))
	assertPairAllow(t, "after-create-envrc", indexed, reference, idxCap, refCap, root, "clean", true, false)
	must(os.Remove(mutFile))
	assertPairAllow(t, "after-remove-envrc", indexed, reference, idxCap, refCap, root, "clean", true, false)

	// Directory replaced by symlink must never reuse stale directory entry.
	must(os.MkdirAll(filepath.Join(root, "swapdir"), 0o755))
	must(os.WriteFile(filepath.Join(root, "swapdir", "ok.txt"), []byte("ok"), 0o644))
	_ = os.Chtimes(filepath.Join(root, "swapdir"), oldTime, oldTime)
	time.Sleep(25 * time.Millisecond)
	assertPairAllow(t, "swapdir-before", indexed, reference, idxCap, refCap, root, "swapdir", true, false)
	must(os.Rename(filepath.Join(root, "swapdir"), filepath.Join(root, "swapdir-orig")))
	must(os.Symlink(outside, filepath.Join(root, "swapdir")))
	assertPairAllow(t, "swapdir-symlink", indexed, reference, idxCap, refCap, root, "swapdir", true, false)

	// maxScan boundary and dynamic maxScan change.
	oldMaxScan := maxScan
	t.Cleanup(func() { maxScan = oldMaxScan })
	maxScan = 3
	assertPairAllow(t, "maxscan-3", indexed, reference, idxCap, refCap, root, "big", true, false)
	maxScan = 100
	assertPairAllow(t, "maxscan-100", indexed, reference, idxCap, refCap, root, "big", true, false)

	// Windows host extension rules differential check.
	oldWin := windowsHost
	t.Cleanup(func() { windowsHost = oldWin })
	windowsHost = true
	winRoot := t.TempDir()
	must(os.MkdirAll(filepath.Join(winRoot, "docs"), 0o755))
	must(os.WriteFile(filepath.Join(winRoot, "docs", "note.lnk"), nil, 0o644))
	winIdx, winRef, winIdxCap, winRefCap := newPairGuards(t, "")
	assertPairAllow(t, "win-dir", winIdx, winRef, winIdxCap, winRefCap, winRoot, "docs", true, false)
	assertPairAllow(t, "win-file", winIdx, winRef, winIdxCap, winRefCap, winRoot, "docs/note.lnk.", false, false)
	windowsHost = oldWin

	// Dynamic rule update via ReloadRules bumps epoch and triggers fallback.
	_, _ = indexed.holds(root, "clean")
	beforeFallbacks := indexed.Stats().Fallbacks
	indexed.Paths["Makefile"] = ""
	reference.Paths["Makefile"] = ""
	must(os.WriteFile(filepath.Join(root, "clean", "Makefile"), []byte("all:"), 0o644))
	indexed.ReloadRules()
	reference.ReloadRules()
	assertPairAllow(t, "after-reload-rules", indexed, reference, idxCap, refCap, root, "clean", true, false)
	if indexed.Stats().Fallbacks <= beforeFallbacks {
		t.Fatalf("expected ReloadRules epoch mismatch fallback, stats=%+v", indexed.Stats())
	}

	// Env rollback switch CAGE_GUARD_INDEX=0 disables indexing completely.
	t.Setenv(EnvGuardIndex, "0")
	statsBeforeOff := indexed.Stats()
	assertPairAllow(t, "env-disabled", indexed, reference, idxCap, refCap, root, "clean", true, false)
	statsAfterOff := indexed.Stats()
	if statsAfterOff != statsBeforeOff {
		t.Fatalf("index counters changed with %s=0: before=%+v after=%+v", EnvGuardIndex, statsBeforeOff, statsAfterOff)
	}
	if indexed.Stats().Mismatches != 0 {
		t.Fatalf("unexpected mismatches: %+v", indexed.Stats())
	}
}

func TestGuardDifferentialEquivalenceRealRepoTree(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Clean("../.."))
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	var files []string
	skipDirs := map[string]bool{".git": true, "node_modules": true, "_output": true}
	err = filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() && skipDirs[d.Name()] {
			return filepath.SkipDir
		}
		rel, rerr := filepath.Rel(repoRoot, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if len(dirs) < 250 {
				dirs = append(dirs, rel)
			}
		} else if len(files) < 150 {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("no repository directories collected")
	}

	indexed, reference, idxCap, refCap := newPairGuards(t, "")
	for _, rel := range dirs {
		assertPairAllow(t, "repo-dir-pass1", indexed, reference, idxCap, refCap, repoRoot, rel, true, false)
	}
	for _, rel := range files {
		assertPairAllow(t, "repo-file-pass1", indexed, reference, idxCap, refCap, repoRoot, rel, false, false)
	}
	// Pass 2 measures steady-state hits and fallback rate across the same real tree.
	statsAfterCold := indexed.Stats()
	for _, rel := range dirs {
		assertPairAllow(t, "repo-dir-pass2", indexed, reference, idxCap, refCap, repoRoot, rel, true, false)
	}
	statsAfterWarm := indexed.Stats()
	if statsAfterWarm.Mismatches != 0 {
		t.Fatalf("real repo differential mismatch: %+v", statsAfterWarm)
	}
	warmHits := statsAfterWarm.Hits - statsAfterCold.Hits
	warmFallbacks := statsAfterWarm.Fallbacks - statsAfterCold.Fallbacks
	warmTotal := warmHits + warmFallbacks + (statsAfterWarm.Misses - statsAfterCold.Misses)
	if warmTotal == 0 {
		t.Fatalf("no warm lookups recorded: cold=%+v warm=%+v", statsAfterCold, statsAfterWarm)
	}
	warmFallbackRate := float64(warmFallbacks) / float64(warmTotal)
	if warmFallbackRate >= 0.01 {
		t.Fatalf("steady-state fallback rate %.4f >= 0.01 (hits=%d fallbacks=%d cold=%+v warm=%+v)", warmFallbackRate, warmHits, warmFallbacks, statsAfterCold, statsAfterWarm)
	}
}

func TestGuardDisagreementFallsBackToFullWalkAndRebuilds(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "d")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, ".envrc"), []byte("export X=1"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-time.Second)
	_ = os.Chtimes(root, oldTime, oldTime)
	_ = os.Chtimes(d, oldTime, oldTime)

	g, err := Load(t.TempDir(), "mismatch-vm")
	if err != nil {
		t.Fatal(err)
	}
	g.VerifyHits = true
	var asked, told []string
	g.Ask = func(_ context.Context, _, msg string) (bool, bool) {
		asked = append(asked, msg)
		return false, true
	}
	g.Tell = func(_, msg string) {
		told = append(told, msg)
	}

	// Warm once so we can capture valid stamps, then inject a poisoned hasHit=false entry.
	_, _ = g.holds(root, "d")
	entry, ok := g.lookupIndex(root, "d")
	if !ok || !entry.hasHit {
		t.Fatalf("expected valid hit entry before poisoning, got ok=%t entry=%+v", ok, entry)
	}
	poisoned := *entry
	poisoned.hasHit = false
	poisoned.rule = ""
	poisoned.racy = false
	g.storeIndex(root, "d", &poisoned)

	if g.Allow(root, "d", true) {
		t.Fatal("poisoned index entry allowed a guarded directory write")
	}
	if len(asked) != 1 || len(told) != 1 {
		t.Fatalf("expected Ask once and Tell once, got asked=%d told=%d", len(asked), len(told))
	}
	if g.Stats().Mismatches != 1 {
		t.Fatalf("expected Mismatches=1, got %+v", g.Stats())
	}
	if _, stillPresent := g.lookupIndex(root, "d"); stillPresent {
		t.Fatal("poisoned index was not cleared after mismatch")
	}
}
