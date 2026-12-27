package guard

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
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

func BenchmarkGuardHolds(b *testing.B) {
	g, err := Load(b.TempDir(), "bench")
	if err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{1000, 5000, 25000} {
		root := makeHoldRoot(b, n)
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			// Warm the index once so the benchmark measures steady-state lookup.
			_, _ = g.holds(root, "d")
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, _ = g.holds(root, "d")
			}
		})
	}
}

func BenchmarkGuardHoldsWalk(b *testing.B) {
	g, err := Load(b.TempDir(), "bench")
	if err != nil {
		b.Fatal(err)
	}
	g.DisableIndex = true
	for _, n := range []int{1000, 5000, 25000} {
		root := makeHoldRoot(b, n)
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, _ = g.holds(root, "d")
			}
		})
	}
}
