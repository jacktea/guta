package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// AssetStream describes a readable local asset resolved by SHA-256 hash.
type AssetStream struct {
	MediaType string
	Reader    io.ReadSeeker
	Size      int64
	ModTime   time.Time
	CloseFn   func() error
}

// Close releases any underlying file handle associated with the stream.
func (a *AssetStream) Close() error {
	if a == nil {
		return nil
	}
	if a.CloseFn != nil {
		return a.CloseFn()
	}
	if c, ok := a.Reader.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

// AssetResolver resolves a validated lowercase 64-char hex SHA-256 asset ID.
type AssetResolver func(ctx context.Context, sha256Hex string) (*AssetStream, error)

// IsValidAssetSHA256 reports whether s is a canonical 64-character hex SHA-256 digest.
func IsValidAssetSHA256(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

// SumSHA256Hex returns the lowercase hex SHA-256 digest of data.
func SumSHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// NewProtocolHandler returns an http.Handler for the `mygo://` custom scheme.
// Requests targeting `mygo://asset/<sha256>` stream local assets via the resolver;
// all other hosts (such as `mygo://localhost/...`) fall back to the embedded frontend.
func NewProtocolHandler(frontendFS fs.FS, resolve AssetResolver) http.Handler {
	var frontend http.Handler
	if frontendFS != nil {
		frontend = mygo.FileServer(frontendFS)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.URL.Host, "asset") {
			serveAssetRequest(w, r, resolve)
			return
		}
		if frontend == nil {
			http.NotFound(w, r)
			return
		}
		frontend.ServeHTTP(w, r)
	})
}

func serveAssetRequest(w http.ResponseWriter, r *http.Request, resolve AssetResolver) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if resolve == nil {
		http.NotFound(w, r)
		return
	}
	rawID := strings.TrimPrefix(r.URL.Path, "/")
	if !IsValidAssetSHA256(rawID) {
		http.Error(w, "invalid asset sha256", http.StatusBadRequest)
		return
	}
	assetID := strings.ToLower(rawID)

	stream, err := resolve(r.Context(), assetID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "failed to load asset", http.StatusInternalServerError)
		return
	}
	defer func() { _ = stream.Close() }()

	if stream == nil || stream.Reader == nil {
		http.NotFound(w, r)
		return
	}

	mediaType := strings.TrimSpace(stream.MediaType)
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+assetID+`"`)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")

	http.ServeContent(w, r, assetID, stream.ModTime, stream.Reader)
}
