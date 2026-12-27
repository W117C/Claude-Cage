package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestProfileIsOffWithoutTheSwitch(t *testing.T) {
	t.Setenv(EnvProfile, "")
	if Enabled() {
		t.Fatal("the profile listener must be off when the switch is unset")
	}
	if Address() != DefaultProfileAddress {
		t.Fatalf("default address = %q", Address())
	}
}

func TestProfileSwitchAcceptsTheUsualSpellings(t *testing.T) {
	for _, value := range []string{"0", "false", "off", "no", "", "  "} {
		t.Setenv(EnvProfile, value)
		if Enabled() {
			t.Errorf("%q must not enable the profile listener", value)
		}
	}
	for _, value := range []string{"1", "true", "on", "yes", "127.0.0.1:6061"} {
		t.Setenv(EnvProfile, value)
		if !Enabled() {
			t.Errorf("%q must enable the profile listener", value)
		}
	}
}

func TestServeProfileDoesNotBindWithoutTheSwitch(t *testing.T) {
	t.Setenv(EnvProfile, "")
	listener, err := ServeProfile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if listener != nil {
		t.Fatal("a listener was opened without the switch")
	}
}

func TestServeProfileRefusesANonLoopbackAddress(t *testing.T) {
	for _, address := range []string{"0.0.0.0:6060", "192.0.2.1:6060", "[::]:6060"} {
		t.Setenv(EnvProfile, "1")
		t.Setenv(EnvProfileAddress, address)
		if _, err := ServeProfile(context.Background()); err == nil {
			t.Fatalf("the profile listener must not bind %s", address)
		}
	}
}

func TestServeProfileServesTheProfilerAndTheMetrics(t *testing.T) {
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
	response, err := client.Get("http://" + listener.Address + "/api/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("metrics returned %d", response.StatusCode)
	}
	var metrics Metrics
	if err := json.NewDecoder(response.Body).Decode(&metrics); err != nil {
		t.Fatal(err)
	}
	if metrics.NumGoroutine <= 0 || metrics.Sys == 0 || metrics.GoVersion == "" {
		t.Fatalf("metrics are empty: %+v", metrics)
	}
}

func TestSnapshotReadsTheRuntimeCounters(t *testing.T) {
	metrics := Snapshot()
	if metrics.HeapAlloc == 0 || metrics.HeapInuse == 0 || metrics.Sys == 0 {
		t.Fatalf("the runtime counters are empty: %+v", metrics)
	}
	if metrics.NumGoroutine <= 0 {
		t.Fatalf("no goroutine is running: %+v", metrics)
	}
}

func TestEnabledIgnoresTheProcessEnvironmentOfOtherRuns(t *testing.T) {
	t.Setenv(EnvProfile, "1")
	if !Enabled() {
		t.Fatal("the switch was not read")
	}
	if err := os.Unsetenv(EnvProfile); err != nil {
		t.Fatal(err)
	}
	if Enabled() {
		t.Fatal("an unset switch must read as off")
	}
}

func TestGuardIndexMetricsCountersAndRates(t *testing.T) {
	before := Snapshot()
	RecordGuardIndexHit()
	RecordGuardIndexHit()
	RecordGuardIndexMiss()
	RecordGuardIndexFallback()
	RecordGuardIndexMismatch()
	after := Snapshot()

	if after.GuardIndexHitsTotal != before.GuardIndexHitsTotal+2 {
		t.Fatalf("hits = %d, want %d", after.GuardIndexHitsTotal, before.GuardIndexHitsTotal+2)
	}
	if after.GuardIndexMissesTotal != before.GuardIndexMissesTotal+1 {
		t.Fatalf("misses = %d, want %d", after.GuardIndexMissesTotal, before.GuardIndexMissesTotal+1)
	}
	if after.GuardIndexFallbackTotal != before.GuardIndexFallbackTotal+1 {
		t.Fatalf("fallbacks = %d, want %d", after.GuardIndexFallbackTotal, before.GuardIndexFallbackTotal+1)
	}
	if after.GuardIndexMismatchTotal != before.GuardIndexMismatchTotal+1 {
		t.Fatalf("mismatches = %d, want %d", after.GuardIndexMismatchTotal, before.GuardIndexMismatchTotal+1)
	}
	total := after.GuardIndexHitsTotal + after.GuardIndexMissesTotal + after.GuardIndexFallbackTotal
	wantHitRate := float64(after.GuardIndexHitsTotal) / float64(total)
	wantFallbackRate := float64(after.GuardIndexFallbackTotal) / float64(total)
	if after.GuardIndexHitRate != wantHitRate {
		t.Fatalf("hit rate = %v, want %v", after.GuardIndexHitRate, wantHitRate)
	}
	if after.GuardIndexFallbackRate != wantFallbackRate {
		t.Fatalf("fallback rate = %v, want %v", after.GuardIndexFallbackRate, wantFallbackRate)
	}
}
