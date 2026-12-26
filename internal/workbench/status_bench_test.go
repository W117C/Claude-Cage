package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/fscount"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

// benchServer builds the same workbench fixture the tests use. The helper the
// tests share takes a *testing.T, so the fixture is rebuilt here for the
// benchmark instead of changing a helper every test depends on.
func benchServer(b *testing.B) *Server {
	b.Helper()
	profile := settledTempDirB(b)
	path := filepath.Join(profile, "config.json")
	c := cage.DefaultConfig()
	p, _ := managedproxy.Load(profile)
	p.Auth = strings.Repeat("secret", 8)
	if err := p.Import("test", "", []byte(`proxies: [{name: qa, type: socks5, server: 192.0.2.1, port: 1}]`), "source", 0, ""); err != nil {
		b.Fatal(err)
	}
	p.Selected = p.Sources[0].Nodes[0].ID
	p.Revision = "test-revision"
	if err := p.Save(profile); err != nil {
		b.Fatal(err)
	}
	c.ProxyURL = p.Endpoint()
	c.ProxyRevision = p.Revision
	if e := writePrivate(path, c); e != nil {
		b.Fatal(e)
	}
	account := &localAccount{path: filepath.Join(profile, "account.json"), record: &accountRecord{Version: 1, Username: "Test"}}
	account.setKey(make([]byte, 32))
	s := &Server{account: account, profile: profile, configPath: path, origin: "http://localhost:17777", token: strings.Repeat("a", 64), session: strings.Repeat("b", 64), preferences: Preferences{Keyboard: "mac"}}
	b.Cleanup(func() {
		s.link().session.close()
		account.lock()
	})
	return s
}

// settledTempDirB is the benchmark twin of the tests' settledTempDir: a
// directory that may still be written into when the benchmark returns.
func settledTempDirB(b *testing.B) string {
	b.Helper()
	dir, err := os.MkdirTemp("", "cage-bench-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		deadline := time.Now().Add(10 * time.Second)
		for {
			err := os.RemoveAll(dir)
			if err == nil || time.Now().After(deadline) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	return dir
}

// BenchmarkStatusSnapshot measures assembling the snapshot the workbench
// polls for: the projects, the environment state, the job and the network
// policy, in one view.
//
// The status view is what every open window polls, so its cost is paid
// continuously and grows with the number of projects and the size of the
// environment state.
func BenchmarkStatusSnapshot(b *testing.B) {
	s := benchServer(b)
	request := httptest.NewRequest(http.MethodGet, s.origin+"/api/status", nil)
	request.Header.Set("Origin", s.origin)
	request.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.session})
	// The server builds its routes once, so the handler is built here too:
	// rebuilding it per iteration would measure route registration instead of
	// the snapshot.
	handler := s.handler()
	b.ReportAllocs()
	// The snapshot's cost is mostly filesystem work. Report the lookups one
	// request makes next to ns/op, so a change that reduces them shows up
	// even when the timing on this machine is noisy. Counting is dormant
	// unless the benchmark turns it on.
	fscount.Start()
	defer fscount.Stop()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			b.Fatalf("status returned %d", response.Code)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(fscount.Stats())/float64(b.N), "fsstat/op")
	b.ReportMetric(float64(fscount.Reads())/float64(b.N), "fsread/op")
	b.ReportMetric(float64(fscount.DefaultEnvDir())/float64(b.N), "defaultenvdir/op")
}

// BenchmarkStatusSnapshotRuntime measures the smaller runtime view, which is
// what the polling window asks for when it only needs the environment state
// and the current job.
func BenchmarkStatusSnapshotRuntime(b *testing.B) {
	s := benchServer(b)
	request := httptest.NewRequest(http.MethodGet, s.origin+"/api/status?view=runtime", nil)
	request.Header.Set("Origin", s.origin)
	request.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.session})
	// The server builds its routes once, so the handler is built here too:
	// rebuilding it per iteration would measure route registration instead of
	// the snapshot.
	handler := s.handler()
	b.ReportAllocs()
	fscount.Start()
	defer fscount.Stop()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			b.Fatalf("status returned %d", response.Code)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(fscount.Stats())/float64(b.N), "fsstat/op")
	b.ReportMetric(float64(fscount.Reads())/float64(b.N), "fsread/op")
	b.ReportMetric(float64(fscount.DefaultEnvDir())/float64(b.N), "defaultenvdir/op")
}

func TestStatusSnapshotEquivalenceAndCounts(t *testing.T) {
	testServerForBench := func(t *testing.T) *Server {
		t.Helper()
		profile := t.TempDir()
		path := filepath.Join(profile, "config.json")
		c := cage.DefaultConfig()
		p, _ := managedproxy.Load(profile)
		p.Auth = strings.Repeat("secret", 8)
		if err := p.Import("test", "", []byte(`proxies: [{name: qa, type: socks5, server: 192.0.2.1, port: 1}]`), "source", 0, ""); err != nil {
			t.Fatal(err)
		}
		p.Selected = p.Sources[0].Nodes[0].ID
		p.Revision = "test-revision"
		if err := p.Save(profile); err != nil {
			t.Fatal(err)
		}
		c.ProxyURL = p.Endpoint()
		c.ProxyRevision = p.Revision
		if e := writePrivate(path, c); e != nil {
			t.Fatal(e)
		}
		account := &localAccount{path: filepath.Join(profile, "account.json"), record: &accountRecord{Version: 1, Username: "Test"}}
		account.setKey(make([]byte, 32))
		s := &Server{account: account, profile: profile, configPath: path, origin: "http://localhost:17777", token: strings.Repeat("a", 64), session: strings.Repeat("b", 64), preferences: Preferences{Keyboard: "mac"}}
		t.Cleanup(func() {
			s.link().session.close()
			account.lock()
		})
		return s
	}

	cases := []struct {
		name  string
		setup func(t *testing.T, profile string)
	}{
		{"fresh profile", func(t *testing.T, profile string) {}},
		{"environment record with identity", func(t *testing.T, profile string) {
			rec, _ := json.Marshal(cage.EnvironmentRecord{
				Directory:         filepath.Join(profile, "env"),
				IdentityDirectory: filepath.Join(profile, "identity"),
			})
			if err := os.WriteFile(filepath.Join(profile, "environment.json"), rec, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"legacy workspace", func(t *testing.T, profile string) {
			legacy := filepath.Join(profile, "legacy")
			prefs, _ := json.Marshal(map[string]string{"workspace": legacy})
			if err := os.WriteFile(filepath.Join(profile, "workbench.json"), prefs, 0o600); err != nil {
				t.Fatal(err)
			}
			vmDir := filepath.Join(profile, "state", "lima", cage.InstanceName(profile, legacy))
			if err := os.MkdirAll(vmDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vmDir, "lima.yaml"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"abandoned installation record", func(t *testing.T, profile string) {
			if err := os.WriteFile(filepath.Join(profile, "macos-guest.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testServerForBench(t)
			tc.setup(t, s.profile)
			handler := s.handler()

			req := httptest.NewRequest(http.MethodGet, s.origin+"/api/status", nil)
			req.Header.Set("Origin", s.origin)
			req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.session})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status returned %d: %s", rec.Code, rec.Body.String())
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			wantDir, wantID := cage.EnvironmentPaths(s.profile)
			wantRunning := vmAlive(s.profile, wantDir)
			wantGuests := s.abandonedGuestList()
			wantEnv := s.abandonedEnvironmentSystem()
			gotGuests, gotEnv := s.abandonedStatus()
			if !slices.Equal(gotGuests, wantGuests) || gotEnv != wantEnv {
				t.Fatalf("abandonedStatus() = (%v, %q), want (%v, %q)", gotGuests, gotEnv, wantGuests, wantEnv)
			}
			if got["environment_directory"] != wantDir || got["environment_identity_directory"] != wantID || got["vm_running"] != wantRunning || got["abandoned_environment"] != wantEnv {
				t.Fatalf("status mismatch: got=%v want=(dir=%q id=%q running=%t env=%q)", got, wantDir, wantID, wantRunning, wantEnv)
			}
			rawGuests, _ := json.Marshal(got["abandoned_guests"])
			wantGuestsJSON, _ := json.Marshal(wantGuests)
			if string(rawGuests) != string(wantGuestsJSON) {
				t.Fatalf("abandoned_guests = %s, want %s", rawGuests, wantGuestsJSON)
			}

			rtReq := httptest.NewRequest(http.MethodGet, s.origin+"/api/status?view=runtime", nil)
			rtReq.Header.Set("Origin", s.origin)
			rtReq.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.session})
			rtRec := httptest.NewRecorder()
			handler.ServeHTTP(rtRec, rtReq)
			if rtRec.Code != http.StatusOK {
				t.Fatalf("runtime status returned %d: %s", rtRec.Code, rtRec.Body.String())
			}
			var rtGot hostCLIStatus
			if err := json.Unmarshal(rtRec.Body.Bytes(), &rtGot); err != nil {
				t.Fatal(err)
			}
			if rtGot.Running != vmAlive(s.profile, cage.EnvironmentDir(s.profile)) {
				t.Fatalf("runtime running = %t, want %t", rtGot.Running, vmAlive(s.profile, cage.EnvironmentDir(s.profile)))
			}
		})
	}

	// Deterministic lookup count and goroutine check on a fresh profile.
	s := testServerForBench(t)
	handler := s.handler()
	req := httptest.NewRequest(http.MethodGet, s.origin+"/api/status", nil)
	req.Header.Set("Origin", s.origin)
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.session})

	fscount.Start()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	fscount.Stop()
	if rec.Code != http.StatusOK {
		t.Fatalf("status returned %d", rec.Code)
	}
	stats, reads, defaultEnv := fscount.Stats(), fscount.Reads(), fscount.DefaultEnvDir()
	t.Logf("single /api/status counts: fsstat=%d fsread=%d defaultenvdir=%d", stats, reads, defaultEnv)
	if stats > 12 || reads > 4 || defaultEnv != 1 {
		t.Fatalf("unexpected /api/status lookup counts: fsstat=%d (want <=12) fsread=%d (want <=4) defaultenvdir=%d (want 1)", stats, reads, defaultEnv)
	}

	beforeGoroutines := runtime.NumGoroutine()
	for i := 0; i < 20; i++ {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, req)
		if r.Code != http.StatusOK {
			t.Fatalf("poll %d returned %d", i, r.Code)
		}
	}
	afterGoroutines := runtime.NumGoroutine()
	if afterGoroutines > beforeGoroutines {
		t.Fatalf("goroutines grew after 20 polls: before=%d after=%d", beforeGoroutines, afterGoroutines)
	}
}
