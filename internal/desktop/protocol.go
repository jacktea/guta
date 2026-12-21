package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/jacktea/gota/internal/vault"
)

// AssetStream describes a readable local asset resolved by SHA-256 hash.
type AssetStream struct {
	MediaType string
	Reader    io.ReadSeeker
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

// NewVaultAssetResolver adapts a Vault's content-addressed asset store to the
// mygo://asset/<sha256> protocol resolver. vaultFn is evaluated per request so
// the resolver always follows the single active vault.
func NewVaultAssetResolver(vaultFn func() *vault.Vault) AssetResolver {
	return func(ctx context.Context, sha256Hex string) (*AssetStream, error) {
		if vaultFn == nil {
			return nil, os.ErrNotExist
		}
		v := vaultFn()
		if v == nil {
			return nil, os.ErrNotExist
		}
		af, err := v.OpenAsset(ctx, sha256Hex)
		if err != nil {
			if errors.Is(err, vault.ErrNotFound) || errors.Is(err, vault.ErrInvalidAsset) {
				return nil, os.ErrNotExist
			}
			return nil, err
		}
		var reader io.ReadSeeker
		if af.Data != nil {
			reader = bytes.NewReader(af.Data)
		} else {
			reader = af.File
		}
		return &AssetStream{
			MediaType: af.Record.MediaType,
			Reader:    reader,
			ModTime:   af.ModTime,
			CloseFn:   af.Close,
		}, nil
	}
}

// NewChainAssetResolver tries each resolver in order until one returns an
// asset. Non-NotExist errors stop the chain and are reported.
func NewChainAssetResolver(resolvers ...AssetResolver) AssetResolver {
	return func(ctx context.Context, sha256Hex string) (*AssetStream, error) {
		for _, resolve := range resolvers {
			if resolve == nil {
				continue
			}
			stream, err := resolve(ctx, sha256Hex)
			if err == nil && stream != nil {
				return stream, nil
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		return nil, os.ErrNotExist
	}
}

// DrawingResolver resolves a cached read-only drawing snapshot. format is
// "" or "svg" for SVG preview, or "png" for raster preview.
type DrawingResolver func(ctx context.Context, drawingID string, version int64, format string) (*AssetStream, error)

// NewVaultDrawingResolver adapts the active vault's local drawing snapshot cache
// to the mygo://drawing/<drawingId>/<version> protocol.
func NewVaultDrawingResolver(vaultFn func() *vault.Vault) DrawingResolver {
	return func(ctx context.Context, drawingID string, version int64, format string) (*AssetStream, error) {
		if vaultFn == nil {
			return nil, os.ErrNotExist
		}
		v := vaultFn()
		if v == nil {
			return nil, os.ErrNotExist
		}
		data, err := v.GetDrawing(ctx, drawingID, version)
		if err != nil {
			if errors.Is(err, vault.ErrDrawingNotFound) || errors.Is(err, vault.ErrInvalidDrawing) || errors.Is(err, vault.ErrNotFound) {
				return nil, os.ErrNotExist
			}
			return nil, err
		}
		wantPNG := strings.EqualFold(strings.TrimSpace(format), "png")
		if wantPNG && data.Snapshot.HasPNG {
			return &AssetStream{
				MediaType: "image/png",
				Reader:    bytes.NewReader(data.PNG),
				ModTime:   data.Snapshot.StoredAt,
			}, nil
		}
		if data.Snapshot.HasSVG {
			return &AssetStream{
				MediaType: "image/svg+xml",
				Reader:    bytes.NewReader(data.SVG),
				ModTime:   data.Snapshot.StoredAt,
			}, nil
		}
		if data.Snapshot.HasPNG {
			return &AssetStream{
				MediaType: "image/png",
				Reader:    bytes.NewReader(data.PNG),
				ModTime:   data.Snapshot.StoredAt,
			}, nil
		}
		return nil, os.ErrNotExist
	}
}

// NewProtocolHandler returns an http.Handler for the `mygo://` custom scheme.
// Requests targeting `mygo://asset/<sha256>` stream local assets via the resolver;
// `mygo://drawing/<drawingId>/<version>` serves cached read-only drawing snapshots;
// all other hosts (such as `mygo://localhost/...`) fall back to the embedded frontend.
func NewProtocolHandler(frontendFS fs.FS, resolve AssetResolver, drawingResolvers ...DrawingResolver) http.Handler {
	var frontend http.Handler
	if frontendFS != nil {
		frontend = mygo.FileServer(frontendFS)
	}
	var drawingResolver DrawingResolver
	for _, r := range drawingResolvers {
		if r != nil {
			drawingResolver = r
			break
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.URL.Host, "asset") {
			serveAssetRequest(w, r, resolve)
			return
		}
		if strings.EqualFold(r.URL.Host, "drawing") {
			serveDrawingRequest(w, r, drawingResolver)
			return
		}
		if frontend == nil {
			http.NotFound(w, r)
			return
		}
		frontend.ServeHTTP(w, r)
	})
}

func serveDrawingRequest(w http.ResponseWriter, r *http.Request, resolve DrawingResolver) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if resolve == nil {
		http.NotFound(w, r)
		return
	}
	trimmed := strings.Trim(strings.TrimPrefix(r.URL.Path, "/"), "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 {
		http.Error(w, "invalid drawing path", http.StatusBadRequest)
		return
	}
	drawingID, err := url.PathUnescape(parts[0])
	if err != nil || !vault.IsValidDrawingID(drawingID) {
		http.Error(w, "invalid drawing id", http.StatusBadRequest)
		return
	}
	version, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || version < 1 {
		http.Error(w, "invalid drawing version", http.StatusBadRequest)
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format != "" && format != "svg" && format != "png" {
		http.Error(w, "invalid drawing format", http.StatusBadRequest)
		return
	}
	stream, err := resolve(r.Context(), drawingID, version, format)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "failed to load drawing snapshot", http.StatusInternalServerError)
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
	w.Header().Set("ETag", fmt.Sprintf("\"%s-v%d-%s\"", drawingID, version, mediaType))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, drawingID, stream.ModTime, stream.Reader)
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
