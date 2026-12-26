package desktopclient

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

// The embedded UI is stored gzip-compressed: webembed holds one .gz copy of
// every file under the UI build's web/ directory, which stays uncompressed
// only for the build check and the baseline measurements. Embedding the
// compressed copy alone keeps both forms out of the executable.
//
//go:embed webembed/*
var assets embed.FS

const (
	embeddedWebRoot  = "webembed"
	compressedSuffix = ".gz"
)

// WebHandler serves the same embedded UI in the full and remote-only clients.
// Clients that accept gzip get the stored compressed bytes; any other client
// gets the decompressed file.
func WebHandler() http.Handler {
	web, _ := fs.Sub(assets, embeddedWebRoot)
	return &webAssets{web: web}
}

type webAssets struct {
	web   fs.FS
	etags sync.Map // file name -> ETag value
}

func (a *webAssets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	compressed, err := fs.ReadFile(a.web, name+compressedSuffix)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	header := w.Header()
	if kind := mime.TypeByExtension(path.Ext(name)); kind != "" {
		header.Set("Content-Type", kind)
	} else {
		header.Set("Content-Type", "application/octet-stream")
	}
	// The same file has two representations, so caches must key on this.
	header.Set("Vary", "Accept-Encoding")
	etag := a.etag(name, compressed)
	header.Set("ETag", etag)
	if matchesETag(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if acceptsGzip(r) {
		header.Set("Content-Encoding", "gzip")
		header.Set("Content-Length", strconv.Itoa(len(compressed)))
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(compressed)
		return
	}
	plain, err := decompressWebFile(compressed)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	header.Set("Content-Length", strconv.Itoa(len(plain)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(plain)
}

// etag identifies the stored bytes of one file. It is computed once per file
// and kept weak because the same file is also served decompressed.
func (a *webAssets) etag(name string, compressed []byte) string {
	if value, ok := a.etags.Load(name); ok {
		return value.(string)
	}
	hash := sha256.Sum256(compressed)
	value := `W/"` + hex.EncodeToString(hash[:16]) + `"`
	a.etags.Store(name, value)
	return value
}

func matchesETag(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || strings.TrimPrefix(candidate, "W/") == strings.TrimPrefix(etag, "W/") {
			return true
		}
	}
	return false
}

// acceptsGzip reports whether the client takes the compressed copy; a coding
// refused with q=0 is not acceptable.
func acceptsGzip(r *http.Request) bool {
	for _, coding := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, parameters, _ := strings.Cut(strings.TrimSpace(coding), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		quality := 1.0
		for _, parameter := range strings.Split(parameters, ";") {
			key, value, ok := strings.Cut(strings.TrimSpace(parameter), "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
				quality = parsed
			}
		}
		return quality > 0
	}
	return false
}

// VerifyWebAssets checks the bytes embedded in this executable against the
// frontend builder's manifest, before a build is accepted for packaging.
func VerifyWebAssets() error {
	web, err := fs.Sub(assets, embeddedWebRoot)
	if err != nil {
		return err
	}
	return verifyWebAssets(web)
}

func verifyWebAssets(web fs.FS) error {
	data, err := readWebFile(web, "build-integrity.json")
	if err != nil {
		return fmt.Errorf("前端完整性清单缺失，请重新构建界面：%w", err)
	}
	var manifest struct {
		Version int               `json:"version"`
		Files   map[string]string `json:"files"`
	}
	if json.Unmarshal(data, &manifest) != nil || manifest.Version != 1 || manifest.Files["index.html"] == "" || manifest.Files["mobile.html"] == "" {
		return fmt.Errorf("前端完整性清单无效，请重新构建界面")
	}
	for name, want := range manifest.Files {
		data, err := readWebFile(web, name)
		if err != nil {
			return fmt.Errorf("前端资源缺失：%s", name)
		}
		hash := sha256.Sum256(data)
		if hex.EncodeToString(hash[:]) != want {
			return fmt.Errorf("前端资源损坏：%s，请重新构建界面", name)
		}
	}
	return nil
}

// readWebFile returns the uncompressed bytes of one file in the embedded
// build. The manifest records the hash of the file as the builder wrote it.
func readWebFile(web fs.FS, name string) ([]byte, error) {
	compressed, err := fs.ReadFile(web, name+compressedSuffix)
	if err != nil {
		return nil, err
	}
	return decompressWebFile(compressed)
}

func decompressWebFile(compressed []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}
