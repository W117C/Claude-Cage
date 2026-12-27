package appupdate

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/env"
)

type retryError struct {
	at     time.Time
	status int // zero on a cached deadline
}

func (e *retryError) Error() string      { return "更新源请求受限，请稍后重试" }
func (e *retryError) RetryAt() time.Time { return e.at }

// Native checks run in separate processes. Share only the GitHub API
// deadline with the About page, never a release decision or a response body.
const retryFile = "app-update-retry-at"

var retryMu sync.Mutex // About checks the source and release concurrently.

func githubRetryAt(profile string) time.Time {
	if profile == "" {
		return time.Time{}
	}
	info, err := os.Lstat(filepath.Join(profile, retryFile))
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len("2006-01-02T15:04:05Z")) {
		return time.Time{}
	}
	data, _ := env.ReadIn(profile, retryFile)
	at, _ := time.Parse(time.RFC3339, string(data))
	return at
}

func rememberGitHubRetry(profile string, err error) {
	retry, ok := err.(*retryError)
	if !ok || profile == "" {
		return
	}
	retryMu.Lock()
	defer retryMu.Unlock()
	if retry.at.After(githubRetryAt(profile)) {
		// Best effort: a read-only profile must still receive the original error.
		_ = env.WriteIn(profile, retryFile, []byte(retry.at.UTC().Format(time.RFC3339)))
	}
}

func (s *State) fail(err error) {
	s.Phase, s.Message, s.Retryable, s.RetryAt = "failed", err.Error(), true, ""
	var delayed interface{ RetryAt() time.Time }
	if errors.As(err, &delayed) {
		s.RetryAt = delayed.RetryAt().UTC().Format(time.RFC3339)
	}
}

func updateSourceError(resp *http.Response, now time.Time) error {
	after := strings.TrimSpace(resp.Header.Get("Retry-After"))
	exhausted := strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0"
	if resp.StatusCode == http.StatusForbidden && after == "" && !exhausted {
		return errors.New("更新源拒绝访问（HTTP 403），请检查所选代理或稍后重试")
	}
	var at time.Time
	if seconds, err := strconv.ParseInt(after, 10, 64); err == nil && seconds >= 0 && seconds <= int64((1<<63-1)/time.Second) {
		at = now.Add(time.Duration(seconds) * time.Second)
	} else if date, err := http.ParseTime(after); err == nil {
		at = date
	}
	if exhausted {
		// Unix seconds through 9999-12-31 fit the RFC3339 native bridge field.
		if seconds, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && seconds > 0 && seconds <= 253402300799 {
			if reset := time.Unix(seconds, 0); reset.After(at) {
				at = reset
			}
		}
	}
	if !at.After(now) {
		at = now.Add(5 * time.Minute)
	}
	// The native protocol carries seconds. Never retry a fractional second early.
	if at.Nanosecond() != 0 {
		at = at.Truncate(time.Second).Add(time.Second)
	}
	return &retryError{at: at, status: resp.StatusCode}
}
