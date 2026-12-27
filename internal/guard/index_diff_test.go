package guard

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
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
	must(os.MkdirAll(filepath.Join(root, "big", "z"), 0o755))
	must(os.WriteFile(filepath.Join(root, "big", "z", ".envrc"), nil, 0o644))
	// Symlink pointing outside root containing a guarded filename.
	must(os.WriteFile(filepath.Join(outside, ".envrc"), []byte("outside"), 0o644))
	must(os.MkdirAll(filepath.Join(root, "linkholder"), 0o755))
	must(os.Symlink(outside, filepath.Join(root, "linkholder", "out")))
	must(os.MkdirAll(filepath.Join(root, "linkname"), 0o755))
	must(os.Symlink(filepath.Join(outside, ".envrc"), filepath.Join(root, "linkname", ".envrc")))

	must(os.MkdirAll(filepath.Join(root, "swapdir"), 0o755))
	must(os.WriteFile(filepath.Join(root, "swapdir", "ok.txt"), []byte("ok"), 0o644))
	must(os.MkdirAll(filepath.Join(root, "policy"), 0o755))
	must(os.WriteFile(filepath.Join(root, "policy", "Makefile"), []byte("all:"), 0o644))
	time.Sleep(racyThreshold + 25*time.Millisecond)

	t.Run("scan-limit", func(t *testing.T) {
		oldMaxScan := maxScan
		t.Cleanup(func() { maxScan = oldMaxScan })
		maxScan = 3
		idx, ref, a, b := newPairGuards(t, "")
		for _, answer := range []bool{true, false} {
			assertPairAllow(t, "over-limit", idx, ref, a, b, root, "big", true, answer)
			if len(a.asked) != 1 || !strings.Contains(a.asked[0], "more than 3 entries") || !strings.Contains(a.asked[0], "once?") {
				t.Fatalf("expected a one-time over-limit prompt: %v", a.asked)
			}
		}
		if idx.Stats().Hits != 1 {
			t.Fatalf("second over-limit check did not hit the index: %+v", idx.Stats())
		}
		maxScan = 100
		assertPairAllow(t, "raised-limit", idx, ref, a, b, root, "big", true, false)
		if len(a.asked) != 1 || !strings.Contains(a.asked[0], "holds .envrc") || idx.Stats().Fallbacks != 1 {
			t.Fatalf("expected the actual rule after rescan: %v, %+v", a.asked, idx.Stats())
		}
	})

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
	// Authorizing a name change does not mean it happened.
	before := indexed.Stats()
	assertPairAllow(t, "repeat-clean", indexed, reference, idxCap, refCap, root, "clean", true, false)
	assertPairAllow(t, "repeat-nested", indexed, reference, idxCap, refCap, root, "nested", true, false)
	if got := indexed.Stats(); got.Hits-before.Hits != 2 {
		t.Fatalf("expected two warm Allow hits, before=%+v after=%+v", before, got)
	}

	// Immediate 0ms mutation inside a previously clean nested directory.
	mutFile := filepath.Join(root, "clean", "sub", ".envrc")
	must(os.WriteFile(mutFile, []byte("export PWN=1"), 0o644))
	assertPairAllow(t, "after-create-envrc", indexed, reference, idxCap, refCap, root, "clean", true, false)
	must(os.Remove(mutFile))
	assertPairAllow(t, "after-remove-envrc", indexed, reference, idxCap, refCap, root, "clean", true, false)

	// Dynamic rule update via ReloadRules bumps epoch and triggers fallback.
	assertPairAllow(t, "before-reload", indexed, reference, idxCap, refCap, root, "policy", true, false)
	beforeFallbacks := indexed.Stats().Fallbacks
	indexed.Paths["Makefile"] = ""
	reference.Paths["Makefile"] = ""
	indexed.ReloadRules()
	reference.ReloadRules()
	assertPairAllow(t, "after-reload-rules", indexed, reference, idxCap, refCap, root, "policy", true, false)
	if indexed.Stats().Fallbacks <= beforeFallbacks {
		t.Fatalf("expected ReloadRules epoch mismatch fallback, stats=%+v", indexed.Stats())
	}

	// Directory replaced by symlink must never reuse a stale directory entry.
	assertPairAllow(t, "swapdir-before", indexed, reference, idxCap, refCap, root, "swapdir", true, false)
	must(os.Rename(filepath.Join(root, "swapdir"), filepath.Join(root, "swapdir-orig")))
	must(os.Symlink(outside, filepath.Join(root, "swapdir")))
	assertPairAllow(t, "swapdir-symlink", indexed, reference, idxCap, refCap, root, "swapdir", true, false)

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

	for _, verify := range []bool{false, true} {
		t.Run(fmt.Sprintf("verify=%t", verify), func(t *testing.T) {
			t.Setenv(EnvGuardVerify, "0")
			indexed, reference, idxCap, refCap := newPairGuards(t, "")
			indexed.VerifyHits = verify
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
			if indexed.idxBytes <= 0 || indexed.idxBytes > maxIndexBytes {
				t.Fatalf("unexpected index budget: %d", indexed.idxBytes)
			}
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			budget := indexed.idxBytes
			indexed.ResetIndex()
			runtime.GC()
			runtime.ReadMemStats(&after)
			runtime.KeepAlive(indexed)
			t.Logf("warm Allow: hits=%d fallbacks=%d lookups=%d accounted=%d B heap change on reset=%d B",
				warmHits, warmFallbacks, warmTotal, budget, int64(after.HeapAlloc)-int64(before.HeapAlloc))
			if warmFallbackRate >= 0.01 || float64(warmHits)/float64(warmTotal) <= 0.99 {
				t.Fatalf("warm hits must exceed 99%% and fallbacks stay below 1%%: rate=%.4f (hits=%d fallbacks=%d cold=%+v warm=%+v)", warmFallbackRate, warmHits, warmFallbacks, statsAfterCold, statsAfterWarm)
			}
		})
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
	time.Sleep(racyThreshold + 25*time.Millisecond)

	for _, verify := range []bool{false, true} {
		t.Run(fmt.Sprintf("verify=%t", verify), func(t *testing.T) {
			g, err := Load(t.TempDir(), "mismatch-vm")
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv(EnvGuardVerify, "0")
			g.VerifyHits = verify
			var asked, told []string
			g.Ask = func(_ context.Context, _, msg string) (bool, bool) {
				asked = append(asked, msg)
				return false, true
			}
			g.Tell = func(_, msg string) {
				told = append(told, msg)
			}

			// Corrupt only the cached conclusion, leaving the directory stamps intact.
			_, _ = g.holds(root, "d", g.loadRules())
			entry := g.lookupIndex(root, "d")
			if entry == nil || entry.found.rule != ".envrc" {
				t.Fatalf("expected valid hit entry before poisoning, got %+v", entry)
			}
			poisoned := *entry
			poisoned.found = hit{}
			if verify {
				// The full verification path also detects a self-consistent but wrong record.
				poisoned.matched = ""
			}
			g.storeIndex(root, "d", &poisoned)

			if g.Allow(root, "d", true) {
				t.Fatal("poisoned index entry allowed a guarded directory write")
			}
			if len(asked) != 1 || len(told) != 1 {
				t.Fatalf("expected Ask once and Tell once, got asked=%d told=%d", len(asked), len(told))
			}
			if stats := g.Stats(); stats.Mismatches != 1 || stats.Fallbacks != 1 {
				t.Fatalf("expected one mismatch and fallback, got %+v", stats)
			}
			if g.lookupIndex(root, "d") != nil {
				t.Fatal("poisoned index was not cleared after mismatch")
			}
			if g.Allow(root, "d", true) || g.lookupIndex(root, "d") == nil {
				t.Fatal("next lookup did not rebuild the index and preserve the refusal")
			}
		})
	}
}

func TestGuardReloadWhileAsking(t *testing.T) {
	a := &asker{answers: []bool{false}}
	g := a.guard(t, "")
	ask := g.Ask
	g.Ask = func(context.Context, string, string) (bool, bool) {
		g.Paths[".envrc"] = "Updated policy"
		g.ReloadRules()
		return true, true
	}
	if g.Allow("/p", ".envrc", false) {
		t.Error("an old dialog authorized a write under the new policy")
	}
	g.Ask = ask
	if g.Allow("/p", ".envrc", false) || len(a.asked) != 1 || !strings.Contains(a.asked[0], "Updated policy") {
		t.Fatalf("new policy did not ask again: %v", a.asked)
	}
}

func TestGuardReloadSnapshot(t *testing.T) {
	g := (&asker{}).guard(t, "")
	g.Ask = func(_ context.Context, _, msg string) (bool, bool) {
		if !strings.Contains(msg, "change .config/mise.toml") {
			t.Errorf("overlapping rules selected inconsistently: %s", msg)
		}
		return true, true
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 100 {
			g.Allow(fmt.Sprint(i), ".config/mise.toml", false)
		}
	})
	for i := range 100 {
		g.Paths[".config/mise.toml"] = fmt.Sprint(i)
		g.ReloadRules()
	}
	wg.Wait()
}

func TestGuardIncompleteScanAsks(t *testing.T) {
	a := &asker{answers: []bool{true, false}}
	g := a.guard(t, "")
	root := filepath.Join(t.TempDir(), "unavailable")
	if !g.Allow(root, "d", true) || g.Allow(root, "d", true) || len(a.asked) != 2 {
		t.Fatalf("an unreadable share must ask each time: %+v", a.asked)
	}
	if !strings.Contains(a.asked[0], "once?") || strings.Contains(a.asked[0], "Until the VM stops") {
		t.Fatalf("unexpected one-time prompt: %q", a.asked[0])
	}
	if g.Stats().Fallbacks != 2 {
		t.Fatalf("incomplete scans must count as fallbacks: %+v", g.Stats())
	}
}

func TestGuardDefaultIndexTracksNestedChanges(t *testing.T) {
	t.Setenv(EnvGuardVerify, "0")
	root := t.TempDir()
	rel := " outer/dir"
	sub := filepath.Join(root, rel, "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "plain"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	old, err := os.Stat(sub)
	if err != nil {
		t.Fatal(err)
	}
	a := &asker{answers: []bool{false}}
	g := a.guard(t, "")
	if !g.Allow(root, rel, true) || g.Stats().Fallbacks != 1 {
		t.Fatalf("fresh stamps did not force a walk: %+v", g.Stats())
	}
	time.Sleep(racyThreshold + 25*time.Millisecond)
	if !g.Allow(root, rel, true) || !g.Allow(root, rel, true) || g.Stats().Hits != 1 {
		t.Fatalf("stable directory was not reused: %+v", g.Stats())
	}
	if err := os.Rename(filepath.Join(sub, "plain"), filepath.Join(sub, ".envrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(sub, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if g.Allow(root, rel, true) || len(a.asked) != 1 || !strings.Contains(a.asked[0], ".envrc") || g.Stats().Fallbacks != 2 {
		t.Fatalf("change after restoring mtime: asked=%+v stats=%+v", a.asked, g.Stats())
	}
}
