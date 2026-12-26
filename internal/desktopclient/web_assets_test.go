package desktopclient

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

// compressBuild stores each file of a build the way the executable embeds it.
func compressBuild(t *testing.T, files map[string][]byte) fstest.MapFS {
	t.Helper()
	embedded := fstest.MapFS{}
	for name, body := range files {
		var buffer bytes.Buffer
		writer := gzip.NewWriter(&buffer)
		if _, err := writer.Write(body); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		embedded[name+compressedSuffix] = &fstest.MapFile{Data: buffer.Bytes()}
	}
	return embedded
}

func TestPackagedWebAssetsRejectDamageAfterBuild(t *testing.T) {
	files := map[string][]byte{
		"index.html":     []byte(`<script type="module" src="/assets/main.js"></script>`),
		"mobile.html":    []byte(`<script type="module" src="/assets/main.js"></script>`),
		"assets/main.js": []byte("export const valid=true;"),
	}
	hashes := map[string]string{}
	for name, body := range files {
		hash := sha256.Sum256(body)
		hashes[name] = hex.EncodeToString(hash[:])
	}
	manifest, _ := json.Marshal(map[string]any{"version": 1, "files": hashes})
	files["build-integrity.json"] = manifest
	embedded := compressBuild(t, files)
	if err := verifyWebAssets(embedded); err != nil {
		t.Fatal(err)
	}
	embedded["assets/main.js"+compressedSuffix].Data = compressBuild(t, map[string][]byte{"assets/main.js": make([]byte, 20)})["assets/main.js"+compressedSuffix].Data
	if err := verifyWebAssets(embedded); err == nil {
		t.Fatal("damaged embedded JavaScript accepted")
	}
	delete(embedded, "assets/main.js"+compressedSuffix)
	if err := verifyWebAssets(embedded); err == nil {
		t.Fatal("missing embedded JavaScript accepted")
	}
	delete(embedded, "build-integrity.json"+compressedSuffix)
	if err := verifyWebAssets(embedded); err == nil {
		t.Fatal("unverified build accepted")
	}
}

// The packaged build is embedded compressed, so the handler has to answer both
// a client that takes gzip and one that does not.
func TestWebHandlerServesStoredCompressedAssets(t *testing.T) {
	handler := WebHandler()

	compressed := httptest.NewRequest(http.MethodGet, "/", nil)
	compressed.Header.Set("Accept-Encoding", "gzip, deflate")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, compressed)
	if response.Code != http.StatusOK {
		t.Fatalf("/ with gzip returned %d", response.Code)
	}
	if encoding := response.Header().Get("Content-Encoding"); encoding != "gzip" {
		t.Fatalf("/ Content-Encoding = %q, want gzip", encoding)
	}
	if vary := response.Header().Get("Vary"); vary != "Accept-Encoding" {
		t.Fatalf("/ Vary = %q", vary)
	}
	etag := response.Header().Get("ETag")
	if etag == "" {
		t.Fatal("/ has no ETag")
	}
	reader, err := gzip.NewReader(bytes.NewReader(response.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := gzipReaderBytes(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(plain, []byte("<html")) {
		t.Fatal("/ did not answer with the entry document")
	}

	identity := httptest.NewRequest(http.MethodGet, "/", nil)
	plainResponse := httptest.NewRecorder()
	handler.ServeHTTP(plainResponse, identity)
	if plainResponse.Code != http.StatusOK {
		t.Fatalf("/ without gzip returned %d", plainResponse.Code)
	}
	if encoding := plainResponse.Header().Get("Content-Encoding"); encoding != "" {
		t.Fatalf("/ without gzip sent Content-Encoding %q", encoding)
	}
	if !bytes.Equal(plainResponse.Body.Bytes(), plain) {
		t.Fatal("the decompressed entry document differs from the compressed one")
	}

	refused := httptest.NewRequest(http.MethodGet, "/", nil)
	refused.Header.Set("Accept-Encoding", "gzip;q=0")
	refusedResponse := httptest.NewRecorder()
	handler.ServeHTTP(refusedResponse, refused)
	if encoding := refusedResponse.Header().Get("Content-Encoding"); encoding != "" {
		t.Fatalf("q=0 still sent Content-Encoding %q", encoding)
	}

	cached := httptest.NewRequest(http.MethodGet, "/", nil)
	cached.Header.Set("If-None-Match", etag)
	cachedResponse := httptest.NewRecorder()
	handler.ServeHTTP(cachedResponse, cached)
	if cachedResponse.Code != http.StatusNotModified {
		t.Fatalf("matching ETag returned %d, want 304", cachedResponse.Code)
	}

	missing := httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil)
	missingResponse := httptest.NewRecorder()
	handler.ServeHTTP(missingResponse, missing)
	if missingResponse.Code != http.StatusNotFound {
		t.Fatalf("missing asset returned %d, want 404", missingResponse.Code)
	}
}

func gzipReaderBytes(reader *gzip.Reader) ([]byte, error) {
	defer reader.Close()
	var out bytes.Buffer
	if _, err := out.ReadFrom(reader); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
