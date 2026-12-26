package workbench

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
