package desktopclient

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
)

// benchAssetPaths returns the paths of the assets the benchmark serves: the
// entry document and the largest shipped file. They are found in the embedded
// build instead of named, because the build hashes its file names and a
// hardcoded name would stop matching after the next rebuild.
func benchAssetPaths(tb testing.TB) (entry string, largest string, size int64) {
	tb.Helper()
	web, err := fs.Sub(assets, "web")
	if err != nil {
		tb.Fatal(err)
	}
	entry = "/index.html"
	err = fs.WalkDir(web, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// The build is embedded compressed; request the file by its real
		// name, which is what the page asks for.
		name := strings.TrimSuffix(path.Join(p), ".gz")
		if info.Size() > size {
			size, largest = info.Size(), "/"+name
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	if largest == "" {
		tb.Fatal("the embedded build has no asset to serve")
	}
	return entry, largest, size
}

// BenchmarkServeAsset measures the static file server that answers every
// request for the embedded workbench UI. It reads the same handler the
// listener uses, so a change to the way assets are served shows up here.
func BenchmarkServeAsset(b *testing.B) {
	handler := WebHandler()
	// The file server answers "/" with the entry document; naming the file
	// itself would only measure its redirect.
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			b.Fatalf("/ returned %d", response.Code)
		}
	}
}

// BenchmarkServeAssetLarge measures the same handler on the biggest asset of
// the build, where the read and the copy dominate.
func BenchmarkServeAssetLarge(b *testing.B) {
	handler := WebHandler()
	_, largest, size := benchAssetPaths(b)
	request := httptest.NewRequest(http.MethodGet, largest, nil)
	b.Logf("largest asset: %s (%d bytes)", largest, size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			b.Fatalf("%s returned %d", largest, response.Code)
		}
	}
}

// BenchmarkServeAssetBody measures the cost of shipping the bytes of one
// asset to a client, which is the part the first-load baseline pays.
func BenchmarkServeAssetBody(b *testing.B) {
	handler := WebHandler()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if _, err := io.Copy(io.Discard, response.Body); err != nil {
			b.Fatal(err)
		}
	}
}
