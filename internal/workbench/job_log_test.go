package workbench

import (
	"strings"
	"testing"
)

// The ring has to keep exactly the trailing jobLogCap bytes that the old
// string append kept, including when a single write crosses the wrap point.
func TestJobLogKeepsTailOfOutput(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
	}{
		{"short", []string{"a", "bc", "def"}},
		{"exactly-cap", []string{strings.Repeat("x", jobLogCap)}},
		{"one-past-cap", []string{strings.Repeat("x", jobLogCap+1)}},
		{"many-small", func() []string {
			var out []string
			for i := 0; i < 5000; i++ {
				out = append(out, "line-0123456789\n")
			}
			return out
		}()},
		{"single-huge", []string{"head", strings.Repeat("y", jobLogCap*2+7), "tail"}},
		{"wrap-boundary", []string{strings.Repeat("a", jobLogCap-3), "bcd", "efg"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := ""
			for _, c := range tc.chunks {
				want += c
				if len(want) > jobLogCap {
					want = want[len(want)-jobLogCap:]
				}
			}
			var l jobLog
			for _, c := range tc.chunks {
				l.write([]byte(c))
			}
			if got := l.String(); got != want {
				t.Fatalf("log tail mismatch: got %d bytes, want %d", len(got), len(want))
			}
			// Reading twice must not rebuild or lose anything.
			if again := l.String(); again != want {
				t.Fatalf("second read changed the log")
			}
		})
	}
}

func TestJobLogResetClearsOutput(t *testing.T) {
	var l jobLog
	l.write([]byte("first run output"))
	if l.String() != "first run output" {
		t.Fatalf("unexpected content %q", l.String())
	}
	l.reset()
	if got := l.String(); got != "" {
		t.Fatalf("reset left %q behind", got)
	}
	l.write([]byte("second"))
	if got := l.String(); got != "second" {
		t.Fatalf("after reset got %q", got)
	}
}
