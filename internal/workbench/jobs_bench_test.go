package workbench

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// benchActiveExecution waits until the running job publishes its execution,
// which the worker does after it takes the operation lock. Without this the
// benchmark would read the empty placeholder and measure nothing.
func benchActiveExecution(b *testing.B, manager *jobManager) *jobExecution {
	b.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		manager.mu.Lock()
		active := manager.active
		manager.mu.Unlock()
		if active != nil {
			return active
		}
		if time.Now().After(deadline) {
			b.Fatal("the job never became active")
		}
		time.Sleep(time.Millisecond)
	}
}

// BenchmarkJobRing measures the job log write path: the place where the
// output of a running job is appended to the state the workbench publishes.
//
// The manager's log grows until it reaches the cap, after which the oldest
// part is dropped. The benchmark writes past that cap, so it measures the
// steady state of a long job and not only the growth of an empty buffer.
func BenchmarkJobRing(b *testing.B) {
	var manager jobManager
	var operation sync.Mutex
	defer manager.close()
	// The job must still be running: a finished job drops the output it is
	// given, and the benchmark would measure nothing at all.
	release := make(chan struct{})
	defer close(release)
	if _, err := manager.submit(&operation, "start", 0, nil, nil, func() error {
		<-release
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	execution := benchActiveExecution(b, &manager)
	line := strings.Repeat("x", 200) + "\n"
	// Fill the log to its cap first, so every measured write also does the
	// trimming a long job does.
	for i := 0; i < 400; i++ {
		if _, err := execution.Write([]byte(line)); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := execution.Write([]byte(line)); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkJobRingSnapshot measures reading the published job state, which
// every status poll does.
func BenchmarkJobRingSnapshot(b *testing.B) {
	var manager jobManager
	var operation sync.Mutex
	defer manager.close()
	release := make(chan struct{})
	defer close(release)
	if _, err := manager.submit(&operation, "start", 0, nil, nil, func() error {
		<-release
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	execution := benchActiveExecution(b, &manager)
	line := strings.Repeat("x", 200) + "\n"
	for i := 0; i < 400; i++ {
		if _, err := execution.Write([]byte(line)); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = manager.snapshot()
	}
}
