package desktop_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"testing/fstest"

	"github.com/jacktea/gota/internal/desktop"
)

func TestProtocolHandlerServesAssetsBySHA256AndRejectsInvalidPaths(t *testing.T) {
	t.Parallel()

	pngSample := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1}
	sum := sha256.Sum256(pngSample)
	validHash := hex.EncodeToString(sum[:])

	frontendFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><div id=app></div>")},
		"app.js":     {Data: []byte("console.log('gota');")},
	}

	resolver := func(_ context.Context, assetID string) (*desktop.AssetStream, error) {
		if assetID != validHash {
			return nil, os.ErrNotExist
		}
		return &desktop.AssetStream{
			MediaType: "image/png",
			Reader:    bytes.NewReader(pngSample),
			Size:      int64(len(pngSample)),
		}, nil
	}

	handler := desktop.NewProtocolHandler(frontendFS, resolver)

	// 1. Valid mygo://asset/<sha256>
	req := httptest.NewRequest(http.MethodGet, "mygo://asset/"+validHash, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET mygo://asset/%s status = %d, want 200", validHash, rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", ct)
	}
	if nosniff := rec.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", nosniff)
	}
	body, _ := io.ReadAll(rec.Result().Body)
	if !bytes.Equal(body, pngSample) {
		t.Fatalf("body = %x, want %x", body, pngSample)
	}

	// 2. Invalid asset IDs / traversal
	for _, bad := range []string{
		"mygo://asset/not-a-hash",
		"mygo://asset/../etc/passwd",
		"mygo://asset/" + validHash + ".png",
		"mygo://asset/",
	} {
		req := httptest.NewRequest(http.MethodGet, bad, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s status = %d, want 400", bad, rec.Code)
		}
	}

	// 3. Missing valid sha256
	missingHash := "0000000000000000000000000000000000000000000000000000000000000000"
	reqMissing := httptest.NewRequest(http.MethodGet, "mygo://asset/"+missingHash, nil)
	recMissing := httptest.NewRecorder()
	handler.ServeHTTP(recMissing, reqMissing)
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("GET missing asset status = %d, want 404", recMissing.Code)
	}

	// 4. Frontend routes fallback to embedded FS
	reqIndex := httptest.NewRequest(http.MethodGet, "mygo://localhost/", nil)
	recIndex := httptest.NewRecorder()
	handler.ServeHTTP(recIndex, reqIndex)
	if recIndex.Code != http.StatusOK || !bytes.Contains(recIndex.Body.Bytes(), []byte("id=app")) {
		t.Fatalf("GET mygo://localhost/ status=%d body=%q", recIndex.Code, recIndex.Body.String())
	}
}
