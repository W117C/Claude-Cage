package guard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func makeHoldRoot(t testing.TB, entries int) string {
	t.Helper()
	root := t.TempDir()
	d := filepath.Join(root, "d")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < entries; i++ {
		p := filepath.Join(d, fmt.Sprintf("f%05d", i))
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func BenchmarkGuardHolds(b *testing.B)     { benchmarkAllow(b, false) }
func BenchmarkGuardHoldsWalk(b *testing.B) { benchmarkAllow(b, true) }

func benchmarkAllow(b *testing.B, walk bool) {
	g, err := Load(b.TempDir(), "bench")
	if err != nil {
		b.Fatal(err)
	}
	g.DisableIndex = walk
	g.Ask = func(context.Context, string, string) (bool, bool) { return false, true }
	sizes := []int{1000, 5000, 25000}
	var roots []string
	for _, n := range sizes {
		roots = append(roots, makeHoldRoot(b, n))
	}
	branched := makeHoldRoot(b, 1000)
	for i := range 128 {
		if err := os.Mkdir(filepath.Join(branched, "d", fmt.Sprint(i)), 0o755); err != nil {
			b.Fatal(err)
		}
	}
	if !walk {
		time.Sleep(racyThreshold + 25*time.Millisecond)
	}
	run := func(name, root string, want bool) {
		b.Run(name, func(b *testing.B) {
			if g.Allow(root, "d", true) != want {
				b.Fatal("unexpected directory decision")
			}
			before := g.Stats()
			samples := make([]int64, min(b.N, 10000))
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				start := time.Now()
				ok := g.Allow(root, "d", true)
				if i < len(samples) {
					samples[i] = time.Since(start).Nanoseconds()
				}
				if ok != want {
					b.Fatal("directory decision changed")
				}
			}
			b.StopTimer()
			if !walk && g.Stats().Hits-before.Hits != uint64(b.N) {
				b.Fatalf("benchmark did not exercise the warm index: %+v", g.Stats())
			}
			slices.Sort(samples)
			for _, p := range []int{50, 99} {
				b.ReportMetric(float64(samples[(len(samples)*p-1)/100]), fmt.Sprintf("p%d-ns/op", p))
			}
		})
	}
	for i, n := range sizes {
		run(fmt.Sprintf("entries=%d", n), roots[i], n <= maxScan)
	}
	run("dirs=128", branched, true)
}
