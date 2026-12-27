// Package observability exposes the host process's own runtime counters and,
// behind an explicit switch, the Go profiler.
//
// Nothing here runs on the default path. Without the switch no listener is
// opened, no port is bound and no endpoint is served, so a normal Cage run
// costs one environment lookup and nothing else.
package observability

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// EnvProfile enables the profile listener. Its value may be a boolean
	// ("1", "true", "on", "yes") or the listen address itself.
	EnvProfile = "CAGE_PROFILE"
	// EnvProfileAddress overrides the listen address of the profile listener.
	EnvProfileAddress = "CAGE_PROFILE_ADDR"
	// DefaultProfileAddress is the loopback address the profile listener uses
	// when nothing else is configured. It is never reachable from the network.
	DefaultProfileAddress = "127.0.0.1:6060"
)

// Metrics is the runtime snapshot the metrics endpoint returns. The fields are
// the ones the M0 baseline needs to compare a change against the numbers
// taken before it.
type Metrics struct {
	HeapAlloc     uint64  `json:"heap_alloc"`
	HeapInuse     uint64  `json:"heap_inuse"`
	NumGoroutine  int     `json:"num_goroutine"`
	Sys           uint64  `json:"sys"`
	TotalAlloc    uint64  `json:"total_alloc"`
	GoVersion     string  `json:"go_version"`
	NumCPU                  int     `json:"num_cpu"`
	GCCPUFraction           float64 `json:"gc_cpu_fraction"`
	GuardIndexHitsTotal     uint64  `json:"guard_index_hits_total"`
	GuardIndexMissesTotal   uint64  `json:"guard_index_misses_total"`
	GuardIndexFallbackTotal uint64  `json:"guard_index_fallback_total"`
	GuardIndexMismatchTotal uint64  `json:"guard_index_mismatch_total"`
	GuardIndexHitRate       float64 `json:"guard_index_hit_rate"`
	GuardIndexFallbackRate  float64 `json:"guard_index_fallback_rate"`
}

var (
	guardIndexHits       atomic.Uint64
	guardIndexMisses     atomic.Uint64
	guardIndexFallbacks  atomic.Uint64
	guardIndexMismatches atomic.Uint64
)

// RecordGuardIndexHit increments the guard directory index hit counter.
func RecordGuardIndexHit() { guardIndexHits.Add(1) }

// RecordGuardIndexMiss increments the guard directory index cold miss counter.
func RecordGuardIndexMiss() { guardIndexMisses.Add(1) }

// RecordGuardIndexFallback increments the guard directory index invalidation fallback counter.
func RecordGuardIndexFallback() { guardIndexFallbacks.Add(1) }

// RecordGuardIndexMismatch increments the guard directory index mismatch counter.
func RecordGuardIndexMismatch() { guardIndexMismatches.Add(1) }

// Snapshot reads the current runtime memory counters.
func Snapshot() Metrics {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	hits := guardIndexHits.Load()
	misses := guardIndexMisses.Load()
	fallbacks := guardIndexFallbacks.Load()
	mismatches := guardIndexMismatches.Load()
	total := hits + misses + fallbacks
	var hitRate, fallbackRate float64
	if total > 0 {
		hitRate = float64(hits) / float64(total)
		fallbackRate = float64(fallbacks) / float64(total)
	}
	return Metrics{
		HeapAlloc:               stats.HeapAlloc,
		HeapInuse:               stats.HeapInuse,
		NumGoroutine:            runtime.NumGoroutine(),
		Sys:                     stats.Sys,
		TotalAlloc:              stats.TotalAlloc,
		GoVersion:               runtime.Version(),
		NumCPU:                  runtime.NumCPU(),
		GCCPUFraction:           stats.GCCPUFraction,
		GuardIndexHitsTotal:     hits,
		GuardIndexMissesTotal:   misses,
		GuardIndexFallbackTotal: fallbacks,
		GuardIndexMismatchTotal: mismatches,
		GuardIndexHitRate:       hitRate,
		GuardIndexFallbackRate:  fallbackRate,
	}
}

// Enabled reports whether the profile listener was asked for. An unset or
// empty variable means off, which is the state of every normal run.
func Enabled() bool {
	value := strings.TrimSpace(os.Getenv(EnvProfile))
	if value == "" {
		return false
	}
	switch strings.ToLower(value) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// Address is where the profile listener binds: an explicit address wins over
// one given in the switch itself, and the loopback default is the fallback.
func Address() string {
	if address := strings.TrimSpace(os.Getenv(EnvProfileAddress)); address != "" {
		return address
	}
	value := strings.TrimSpace(os.Getenv(EnvProfile))
	if strings.Contains(value, ":") {
		return value
	}
	return DefaultProfileAddress
}

// MetricsHandler serves the runtime counters as JSON.
func MetricsHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(Snapshot())
	})
}

// Listener is a running profile listener.
type Listener struct {
	// Address is the address actually bound, which differs from the requested
	// one when the port was left to the system.
	Address string

	server   *http.Server
	listener net.Listener
}

// Close stops the listener.
func (l *Listener) Close() error {
	if l == nil || l.server == nil {
		return nil
	}
	return l.server.Close()
}

// ServeProfile starts the loopback profile listener when the switch is on.
// It returns nil without binding anything when the switch is off, and an
// error when the address cannot be bound: a host that cannot be profiled
// still has to run.
func ServeProfile(ctx context.Context) (*Listener, error) {
	if !Enabled() {
		return nil, nil
	}
	address := Address()
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	network := "tcp"
	// A profile of the host must not be reachable from another machine, even
	// when the address was configured by hand.
	if !isLoopback(host) {
		return nil, errors.New("observability: the profile listener only binds to a loopback address")
	}
	listener, err := net.Listen(network, net.JoinHostPort(host, port))
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/api/metrics", MetricsHandler())
	if profile := ProfileHandler(); profile != nil {
		mux.Handle("/debug/pprof/", profile)
	}
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ready":true}` + "\n"))
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	served := &Listener{Address: listener.Addr().String(), server: server, listener: listener}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return
		}
	}()
	go func() {
		<-ctx.Done()
		_ = served.Close()
	}()
	return served, nil
}

// isLoopback reports whether the host part of an address names this machine
// only.
func isLoopback(host string) bool {
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
