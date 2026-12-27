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
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/jacktea/guta/internal/platform"
	"github.com/jacktea/guta/internal/vault"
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
		af, err := v.OpenObject(ctx, sha256Hex)
		if err != nil {
			if errors.Is(err, vault.ErrNotFound) || errors.Is(err, vault.ErrInvalidObject) {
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

// PluginResolver resolves one static plugin asset under plugins/<plugin_id>/.
// relPath is a validated slash-separated relative path with no traversal segments.
type PluginResolver func(ctx context.Context, pluginID, relPath string) (*AssetStream, error)

// FontResolver resolves one whitelisted font ID to a readable stream.
type FontResolver func(ctx context.Context, fontID string) (*AssetStream, error)

// ProtocolOptions configures optional plugin/font channels on the mygo:// protocol.
type ProtocolOptions struct {
	// PluginsDir overrides the default app-support plugins/ directory.
	PluginsDir string
	// FontsDir overrides the default app-support fonts/ directory.
	FontsDir string
	// PluginResolver overrides filesystem plugin resolution when set.
	PluginResolver PluginResolver
	// FontResolver overrides filesystem font resolution when set.
	FontResolver FontResolver
	// FontWhitelist optionally restricts font IDs to an explicit allowlist.
	FontWhitelist []string
}

var (
	pluginIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	fontIDPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	fontExtPattern  = regexp.MustCompile(`(?i)\.(ttf|otf|woff2?|ttc|eot)$`)
)

// NewProtocolHandler returns an http.Handler for the `mygo://` custom scheme.
// Requests targeting `mygo://asset/<sha256>` stream local assets via the resolver;
// `mygo://drawing/<drawingId>/<version>` serves cached read-only drawing snapshots;
// `mygo://plugin/<plugin_id>/<path>` serves read-only local plugin files from the
// app support directory; `mygo://font/<font_id>` streams whitelisted fonts;
// all other hosts (such as `mygo://localhost/...`) fall back to the embedded frontend.
func NewProtocolHandler(frontendFS fs.FS, resolve AssetResolver, drawingResolvers ...DrawingResolver) http.Handler {
	return NewProtocolHandlerWithOptions(frontendFS, resolve, ProtocolOptions{}, drawingResolvers...)
}

// NewProtocolHandlerWithOptions builds the mygo:// handler with explicit plugin
// and font channel configuration (primarily for tests and embedders).
func NewProtocolHandlerWithOptions(frontendFS fs.FS, resolve AssetResolver, opts ProtocolOptions, drawingResolvers ...DrawingResolver) http.Handler {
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
	pluginResolver := opts.PluginResolver
	if pluginResolver == nil {
		pluginResolver = NewFilesystemPluginResolver(opts.PluginsDir)
	}
	fontResolver := opts.FontResolver
	if fontResolver == nil {
		fontResolver = NewFilesystemFontResolver(opts.FontsDir, opts.FontWhitelist)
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
		if strings.EqualFold(r.URL.Host, "plugin") {
			servePluginRequest(w, r, pluginResolver)
			return
		}
		if strings.EqualFold(r.URL.Host, "font") {
			serveFontRequest(w, r, fontResolver)
			return
		}
		if (strings.EqualFold(r.URL.Host, "localhost") || r.URL.Host == "") &&
			strings.HasPrefix(r.URL.Path, "/pdfjs/") {
			servePdfJsRequest(w, r, frontendFS)
			return
		}
		if frontend == nil {
			http.NotFound(w, r)
			return
		}
		frontend.ServeHTTP(w, r)
	})
}

// servePdfJsRequest serves the vendored PDF.js offline resources (worker,
// CMaps and standard fonts) from the embedded frontend filesystem under
// /pdfjs/. It rejects traversal and sets explicit MIME types for .mjs/.bcmap.
func servePdfJsRequest(w http.ResponseWriter, r *http.Request, frontendFS fs.FS) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if frontendFS == nil {
		http.NotFound(w, r)
		return
	}
	escaped := strings.TrimPrefix(r.URL.EscapedPath(), "/")
	if strings.Contains(escaped, "%") {
		http.Error(w, "invalid pdfjs path", http.StatusBadRequest)
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, "/pdfjs/")
	cleanRel, ok := cleanPluginRelPath(rel)
	if !ok {
		http.Error(w, "invalid pdfjs path", http.StatusBadRequest)
		return
	}
	file, err := frontendFS.Open("pdfjs/" + cleanRel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "failed to load pdfjs asset", http.StatusInternalServerError)
		return
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || info.IsDir() || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	data, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, "failed to read pdfjs asset", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", pdfJsMimeType(cleanRel))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, filepath.Base(cleanRel), info.ModTime(), bytes.NewReader(data))
}

func pdfJsMimeType(relPath string) string {
	switch strings.ToLower(filepath.Ext(relPath)) {
	case ".mjs", ".js":
		return "text/javascript; charset=utf-8"
	case ".bcmap", ".pfb":
		return "application/octet-stream"
	case ".ttf":
		return "font/ttf"
	case ".otf":
		return "font/otf"
	case ".wasm":
		return "application/wasm"
	case ".json":
		return "application/json; charset=utf-8"
	}
	return pluginMimeType(relPath)
}

func defaultPluginsDir() string {
	base, err := platform.AppSupportDir()
	if err != nil || strings.TrimSpace(base) == "" {
		return ""
	}
	return filepath.Join(base, "plugins")
}

func defaultFontsDir() string {
	base, err := platform.AppSupportDir()
	if err != nil || strings.TrimSpace(base) == "" {
		return ""
	}
	return filepath.Join(base, "fonts")
}

// NewFilesystemPluginResolver resolves plugin files beneath pluginsRoot/<plugin_id>/.
// An empty pluginsRoot uses the per-user app support plugins/ directory.
func NewFilesystemPluginResolver(pluginsRoot string) PluginResolver {
	return func(_ context.Context, pluginID, relPath string) (*AssetStream, error) {
		root := strings.TrimSpace(pluginsRoot)
		if root == "" {
			root = defaultPluginsDir()
		}
		if root == "" {
			return nil, os.ErrNotExist
		}
		if !pluginIDPattern.MatchString(pluginID) || pluginID == "." || pluginID == ".." {
			return nil, errInvalidPluginPath
		}
		cleanRel, ok := cleanPluginRelPath(relPath)
		if !ok {
			return nil, errInvalidPluginPath
		}
		pluginDir := filepath.Join(root, pluginID)
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, os.ErrNotExist
			}
			return nil, err
		}
		realPluginDir, err := filepath.EvalSymlinks(pluginDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, os.ErrNotExist
			}
			return nil, err
		}
		if !pathWithinRoot(realRoot, realPluginDir) || realPluginDir == realRoot {
			return nil, errPluginPathEscape
		}
		target := filepath.Join(realPluginDir, filepath.FromSlash(cleanRel))
		realTarget, err := filepath.EvalSymlinks(target)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, os.ErrNotExist
			}
			return nil, err
		}
		if !pathWithinRoot(realPluginDir, realTarget) {
			return nil, errPluginPathEscape
		}
		return openStaticAssetStream(realTarget, pluginMimeType(realTarget))
	}
}

var (
	errInvalidPluginPath  = errors.New("desktop: invalid plugin path")
	errPluginPathEscape   = errors.New("desktop: plugin path escapes plugin root")
	errInvalidFontPath    = errors.New("desktop: invalid font path")
	errFontNotWhitelisted = errors.New("desktop: font not whitelisted")
)

func pathWithinRoot(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func cleanPluginRelPath(raw string) (string, bool) {
	if raw == "" || strings.HasPrefix(raw, "/") || strings.Contains(raw, "\\") || strings.ContainsRune(raw, 0) {
		return "", false
	}
	if decoded, err := url.PathUnescape(raw); err != nil || decoded != raw {
		return "", false
	}
	parts := strings.Split(raw, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
		if strings.ContainsAny(part, "\\:%") {
			return "", false
		}
	}
	return strings.Join(parts, "/"), true
}

func openStaticAssetStream(path, mediaType string) (*AssetStream, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, os.ErrNotExist
	}
	if strings.TrimSpace(mediaType) == "" {
		mediaType = "application/octet-stream"
	}
	return &AssetStream{
		MediaType: mediaType,
		Reader:    file,
		ModTime:   info.ModTime(),
		CloseFn:   file.Close,
	}, nil
}

func pluginMimeType(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".js", ".mjs", ".cjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".json", ".map":
		return "application/json"
	case ".wasm":
		return "application/wasm"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".ttf":
		return "font/ttf"
	case ".otf":
		return "font/otf"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt
	}
	return "application/octet-stream"
}

func fontMimeType(fontID string) string {
	switch strings.ToLower(filepath.Ext(fontID)) {
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".ttf":
		return "font/ttf"
	case ".otf":
		return "font/otf"
	case ".ttc":
		return "font/collection"
	case ".eot":
		return "application/vnd.ms-fontobject"
	}
	return "application/octet-stream"
}

// NewFilesystemFontResolver streams whitelisted font files from fontsDir
// (default: app support fonts/). When whitelist is non-empty only those IDs
// are permitted; otherwise safe font filenames inside fontsDir are permitted.
func NewFilesystemFontResolver(fontsDir string, whitelist []string) FontResolver {
	var allowed map[string]struct{}
	if len(whitelist) > 0 {
		allowed = make(map[string]struct{}, len(whitelist))
		for _, id := range whitelist {
			allowed[id] = struct{}{}
		}
	}
	return func(_ context.Context, fontID string) (*AssetStream, error) {
		if !fontIDPattern.MatchString(fontID) || fontID == "." || fontID == ".." ||
			strings.ContainsAny(fontID, "/\\") || !fontExtPattern.MatchString(fontID) {
			return nil, errInvalidFontPath
		}
		if allowed != nil {
			if _, ok := allowed[fontID]; !ok {
				return nil, errFontNotWhitelisted
			}
		}
		root := strings.TrimSpace(fontsDir)
		if root == "" {
			root = defaultFontsDir()
		}
		if root == "" {
			return nil, os.ErrNotExist
		}
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, os.ErrNotExist
			}
			return nil, err
		}
		target := filepath.Join(realRoot, fontID)
		realTarget, err := filepath.EvalSymlinks(target)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, os.ErrNotExist
			}
			return nil, err
		}
		if !pathWithinRoot(realRoot, realTarget) || realTarget == realRoot {
			return nil, errFontNotWhitelisted
		}
		return openStaticAssetStream(realTarget, fontMimeType(fontID))
	}
}

func servePluginRequest(w http.ResponseWriter, r *http.Request, resolve PluginResolver) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if resolve == nil {
		http.NotFound(w, r)
		return
	}
	escaped := strings.TrimPrefix(r.URL.EscapedPath(), "/")
	if strings.Contains(escaped, "%") {
		// Encoded traversal or separators are never valid plugin static paths.
		http.Error(w, "invalid plugin path", http.StatusBadRequest)
		return
	}
	trimmed := strings.Trim(r.URL.Path, "/")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) != 2 {
		http.Error(w, "invalid plugin path", http.StatusBadRequest)
		return
	}
	pluginID, err := url.PathUnescape(parts[0])
	if err != nil || !pluginIDPattern.MatchString(pluginID) {
		http.Error(w, "invalid plugin id", http.StatusBadRequest)
		return
	}
	relPath, ok := cleanPluginRelPath(parts[1])
	if !ok {
		http.Error(w, "invalid plugin path", http.StatusBadRequest)
		return
	}
	stream, err := resolve(r.Context(), pluginID, relPath)
	if err != nil {
		if errors.Is(err, errInvalidPluginPath) {
			http.Error(w, "invalid plugin path", http.StatusBadRequest)
			return
		}
		if errors.Is(err, errPluginPathEscape) {
			http.Error(w, "forbidden plugin path", http.StatusForbidden)
			return
		}
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "failed to load plugin asset", http.StatusInternalServerError)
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
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, filepath.Base(relPath), stream.ModTime, stream.Reader)
}

func serveFontRequest(w http.ResponseWriter, r *http.Request, resolve FontResolver) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if resolve == nil {
		http.NotFound(w, r)
		return
	}
	escaped := strings.TrimPrefix(r.URL.EscapedPath(), "/")
	if strings.Contains(escaped, "%") {
		http.Error(w, "invalid font path", http.StatusBadRequest)
		return
	}
	trimmed := strings.Trim(r.URL.Path, "/")
	if trimmed == "" || strings.Contains(trimmed, "/") {
		http.Error(w, "invalid font path", http.StatusBadRequest)
		return
	}
	fontID, err := url.PathUnescape(trimmed)
	if err != nil || !fontIDPattern.MatchString(fontID) {
		http.Error(w, "invalid font id", http.StatusBadRequest)
		return
	}
	stream, err := resolve(r.Context(), fontID)
	if err != nil {
		if errors.Is(err, errInvalidFontPath) {
			http.Error(w, "invalid font path", http.StatusBadRequest)
			return
		}
		if errors.Is(err, errFontNotWhitelisted) {
			http.Error(w, "font not allowed", http.StatusForbidden)
			return
		}
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "failed to load font", http.StatusInternalServerError)
		return
	}
	defer func() { _ = stream.Close() }()
	if stream == nil || stream.Reader == nil {
		http.NotFound(w, r)
		return
	}
	mediaType := strings.TrimSpace(stream.MediaType)
	if mediaType == "" {
		mediaType = fontMimeType(fontID)
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, fontID, stream.ModTime, stream.Reader)
}

var drawingVersionPattern = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)

func serveDrawingRequest(w http.ResponseWriter, r *http.Request, resolve DrawingResolver) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if resolve == nil {
		http.NotFound(w, r)
		return
	}
	if strings.Contains(r.URL.EscapedPath(), "%") {
		http.Error(w, "invalid drawing path", http.StatusBadRequest)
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
	if !drawingVersionPattern.MatchString(parts[1]) {
		http.Error(w, "invalid drawing version", http.StatusBadRequest)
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
