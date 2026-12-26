//go:build cagepprof

package observability

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// TestServeProfileServesTheProfiler checks that the switch opens the Go
// profiler on the loopback address.
func TestServeProfileServesTheProfiler(t *testing.T) {
	t.Setenv(EnvProfile, "1")
	t.Setenv(EnvProfileAddress, "127.0.0.1:0")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listener, err := ServeProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	for _, path := range []string{"/debug/pprof/", "/debug/pprof/cmdline", "/debug/pprof/symbol"} {
		response, err := client.Get("http://" + listener.Address + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Errorf("%s returned %d", path, response.StatusCode)
		}
	}
}
