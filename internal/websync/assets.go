package websync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jacktea/gota/internal/vault"
)

// AssetFetchProgress reports streaming on-demand download progress.
type AssetFetchProgress struct {
	AssetID         string `json:"asset_id"`
	BytesDownloaded int64  `json:"bytes_downloaded"`
	TotalBytes      int64  `json:"total_bytes"`
	Done            bool   `json:"done,omitempty"`
}

type remoteAssetEntry struct {
	Name         string
	Size         int64
	LastModified time.Time
}

type assetUpload struct {
	sha  string
	rel  string
	ext  string
	mime string
}

// uploadReferencedAssets uploads every asset referenced by the node using the
// unified Node.ReferencedAssetIDs contract (KDoc body, Blob, previews,
// annotations sidecar, embedded drawings, and native Markdown links).
func (e *Engine) uploadReferencedAssets(ctx context.Context, client *Client, node *vault.Node) (int, error) {
	if node == nil {
		return 0, nil
	}
	refs := e.vault.NodeReferencedAssetIDs(node)
	var missing []assetUpload
	for _, rawID := range refs {
		sha, err := vault.NormalizeAssetSHA256(rawID)
		if err != nil {
			continue
		}
		rec, err := e.vault.GetAssetRecord(ctx, sha)
		if err != nil {
			continue
		}
		rel := path.Join("assets", sha[:2], sha+"."+rec.Extension)
		head, herr := client.Head(ctx, rel)
		if herr != nil {
			return 0, herr
		}
		if head.Exists {
			continue
		}
		missing = append(missing, assetUpload{sha: sha, rel: rel, ext: rec.Extension, mime: rec.MediaType})
	}
	if len(missing) == 0 {
		return 0, nil
	}
	if err := client.EnsureCollection(ctx, "assets"); err != nil {
		return 0, err
	}
	prefixes := make(map[string]bool)
	for _, m := range missing {
		prefixes[path.Join("assets", m.sha[:2])] = true
	}
	for prefix := range prefixes {
		if err := client.EnsureCollection(ctx, prefix); err != nil {
			return 0, err
		}
	}
	const maxWorkers = 4
	workers := maxWorkers
	if len(missing) < workers {
		workers = len(missing)
	}
	jobs := make(chan assetUpload)
	var uploaded int32
	var firstErr error
	var errMu sync.Mutex
	var wg sync.WaitGroup
	setErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if err := e.uploadAsset(ctx, client, job); err != nil {
					setErr(err)
					continue
				}
				atomic.AddInt32(&uploaded, 1)
			}
		}()
	}
	for _, m := range missing {
		jobs <- m
	}
	close(jobs)
	wg.Wait()
	return int(uploaded), firstErr
}

// uploadAsset streams one local asset to WebDAV. NoopCipher streams the stored
// plaintext file directly with SHA-256 verification; future StreamingBlobCipher
// implementations can encrypt into a temp file and stream that; the legacy
// whole-blob BlobCipher path remains compatible by sealing in memory.
func (e *Engine) uploadAsset(ctx context.Context, client *Client, job assetUpload) error {
	if _, isNoop := e.cipher.(vault.NoopCipher); isNoop {
		af, err := e.vault.OpenAsset(ctx, job.sha)
		if err != nil {
			return fmt.Errorf("websync: read asset %s: %w", job.sha, err)
		}
		defer func() { _ = af.Close() }()
		if af.File == nil {
			return fmt.Errorf("websync: open asset %s: no seekable file handle", job.sha)
		}
		size := int64(0)
		if info, serr := af.File.Stat(); serr == nil {
			size = info.Size()
		} else if af.Record.ByteSize > 0 {
			size = af.Record.ByteSize
		}
		hasher := sha256.New()
		reader := io.TeeReader(af.File, hasher)
		if _, err := client.PutReader(ctx, job.rel, reader, size, "", job.mime); err != nil {
			return fmt.Errorf("websync: upload asset %s: %w", job.sha, err)
		}
		if got := hex.EncodeToString(hasher.Sum(nil)); got != job.sha {
			return fmt.Errorf("websync: upload asset %s checksum mismatch: local stream hashed %s", job.sha, got)
		}
		return nil
	}
	if streamCipher, ok := e.cipher.(vault.StreamingBlobCipher); ok {
		af, err := e.vault.OpenAsset(ctx, job.sha)
		if err != nil {
			return fmt.Errorf("websync: read asset %s: %w", job.sha, err)
		}
		defer func() { _ = af.Close() }()
		tmp, err := os.CreateTemp(e.vault.TempDir(), "upload-*.tmp")
		if err != nil {
			return fmt.Errorf("websync: temp encrypted asset %s: %w", job.sha, err)
		}
		tmpName := tmp.Name()
		defer func() { _ = os.Remove(tmpName) }()
		if err := streamCipher.EncryptStream(tmp, af); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("websync: encrypt asset %s: %w", job.sha, err)
		}
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return err
		}
		size := int64(0)
		if info, serr := tmp.Stat(); serr == nil {
			size = info.Size()
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			_ = tmp.Close()
			return err
		}
		_, perr := client.PutReader(ctx, job.rel, tmp, size, "", job.mime)
		_ = tmp.Close()
		if perr != nil {
			return fmt.Errorf("websync: upload asset %s: %w", job.sha, perr)
		}
		return nil
	}
	// Legacy whole-blob BlobCipher path (Phase 1 E2EE seam fallback).
	_, plaintext, err := e.vault.ReadAssetBytes(ctx, job.sha)
	if err != nil {
		return fmt.Errorf("websync: read asset %s: %w", job.sha, err)
	}
	sealed, err := e.cipher.Encrypt(plaintext)
	if err != nil {
		return fmt.Errorf("websync: encrypt asset %s: %w", job.sha, err)
	}
	if _, err := client.Put(ctx, job.rel, sealed, "", job.mime); err != nil {
		return fmt.Errorf("websync: upload asset %s: %w", job.sha, err)
	}
	return nil
}

// downloadReferencedAssets hot-pulls small assets (<= LazyAssetFetch threshold)
// or all assets when SyncAllOffline is enabled. Large assets are recorded as
// remote-only state and fetched on demand when their node is opened.
func (e *Engine) downloadReferencedAssets(ctx context.Context, client *Client, node *vault.Node) (int, error) {
	if node == nil {
		return 0, nil
	}
	visited := make(map[string]bool)
	deferred := 0
	var errs []error
	for {
		refs := e.vault.NodeReferencedAssetIDs(node)
		pending := false
		for _, rawID := range refs {
			sha, err := vault.NormalizeAssetSHA256(rawID)
			if err != nil {
				continue
			}
			if visited[sha] {
				continue
			}
			visited[sha] = true
			pending = true
			if _, err := e.vault.GetAssetRecord(ctx, sha); err == nil {
				continue
			}
			info, ok := e.lookupRemoteAsset(ctx, client, sha)
			if !ok {
				continue
			}
			size := e.effectiveRemoteAssetSize(node, sha, info.Size)
			if !e.shouldAutoFetchAsset(size) {
				_, alreadyRecorded, _ := e.vault.GetRemoteAssetState(ctx, sha)
				state := vault.RemoteAssetState{
					SHA256:       sha,
					Extension:    assetExtensionFromRemoteName(sha, info.Name),
					MediaType:    assetMediaTypeForNode(node, sha, assetExtensionFromRemoteName(sha, info.Name)),
					ByteSize:     size,
					RemotePath:   path.Join("assets", sha[:2], info.Name),
					LastModified: info.LastModified,
					RecordedAt:   e.clock.Now().UTC(),
				}
				if rerr := e.vault.RecordRemoteAssetState(ctx, state); rerr != nil {
					errs = append(errs, fmt.Errorf("websync: record remote-only asset %s: %w", sha, rerr))
				}
				if !alreadyRecorded {
					deferred++
				}
				continue
			}
			if _, derr := e.downloadRemoteAsset(ctx, client, sha, info, nil); derr != nil {
				if errors.Is(derr, ErrRemoteNotFound) || errors.Is(derr, vault.ErrNotFound) {
					continue
				}
				errs = append(errs, fmt.Errorf("websync: download asset %s: %w", sha, derr))
			}
		}
		if !pending {
			break
		}
	}
	return deferred, errors.Join(errs...)
}

func (e *Engine) pullPendingNodeAssets(ctx context.Context, client *Client, local map[string]*vault.Node, res *Result, appendErr func(error)) {
	states, err := e.vault.ListRemoteAssetStates(ctx)
	if err != nil {
		appendErr(err)
		return
	}
	if len(states) == 0 && !e.SyncAllOffline() {
		return
	}
	ids := make([]string, 0, len(local))
	for id := range local {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		node := local[id]
		if node == nil || node.IsDeleted() {
			continue
		}
		deferred, derr := e.downloadReferencedAssets(ctx, client, node)
		res.AssetsDeferred += deferred
		if derr != nil {
			appendErr(derr)
		}
	}
}

func (e *Engine) shouldAutoFetchAsset(size int64) bool {
	if e.SyncAllOffline() {
		return true
	}
	if size <= 0 {
		return true
	}
	return size <= e.LazyAssetThreshold()
}

func (e *Engine) effectiveRemoteAssetSize(node *vault.Node, sha string, remoteSize int64) int64 {
	if node != nil && node.Blob != nil && node.Blob.AssetID == sha && node.Blob.ByteSize > 0 {
		if _, isNoop := e.cipher.(vault.NoopCipher); !isNoop || remoteSize <= 0 {
			return node.Blob.ByteSize
		}
	}
	if remoteSize > 0 {
		return remoteSize
	}
	if node != nil && node.Blob != nil && node.Blob.AssetID == sha {
		return node.Blob.ByteSize
	}
	return 0
}

func assetExtensionFromRemoteName(sha, name string) string {
	prefix := sha + "."
	if strings.HasPrefix(name, prefix) {
		ext := strings.ToLower(strings.TrimPrefix(name, prefix))
		if ext != "" && !strings.ContainsAny(ext, "/\\.") {
			return ext
		}
	}
	if idx := strings.LastIndex(name, "."); idx > 0 && idx < len(name)-1 {
		return strings.ToLower(name[idx+1:])
	}
	return "bin"
}

func assetMediaTypeForNode(node *vault.Node, sha, ext string) string {
	if node != nil && node.Blob != nil && node.Blob.AssetID == sha && strings.TrimSpace(node.Blob.MimeType) != "" {
		return node.Blob.MimeType
	}
	if node != nil {
		if node.PreviewSVGAssetID == sha {
			return "image/svg+xml"
		}
		if node.PreviewPNGAssetID == sha {
			return "image/png"
		}
		for _, drw := range node.EmbeddedDrawings {
			switch sha {
			case drw.SchemaAssetID:
				return vault.DrawingMimeType
			case drw.SVGAssetID:
				return "image/svg+xml"
			case drw.PNGAssetID:
				return "image/png"
			}
		}
	}
	if mt := mime.TypeByExtension("." + ext); mt != "" {
		if idx := strings.IndexByte(mt, ';'); idx >= 0 {
			mt = strings.TrimSpace(mt[:idx])
		}
		return mt
	}
	return ""
}

// FetchAsset ensures one asset is available locally, streaming it from the
// remote when needed with progress callbacks and ctx cancellation.
func (e *Engine) FetchAsset(ctx context.Context, assetID string, onProgress func(AssetFetchProgress)) (*vault.AssetRecord, error) {
	if e == nil {
		return nil, errors.New("websync: nil engine")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sha, err := vault.NormalizeAssetSHA256(assetID)
	if err != nil {
		return nil, err
	}
	if rec, err := e.vault.GetAssetRecord(ctx, sha); err == nil {
		if onProgress != nil {
			onProgress(AssetFetchProgress{AssetID: sha, BytesDownloaded: rec.ByteSize, TotalBytes: rec.ByteSize, Done: true})
		}
		return &rec, nil
	}
	client, _, err := e.configuredClient(ctx)
	if err != nil {
		return nil, err
	}
	info, ok := e.lookupRemoteAsset(ctx, client, sha)
	if !ok {
		e.invalidateRemoteAssetDir(sha[:2])
		info, ok = e.lookupRemoteAsset(ctx, client, sha)
	}
	if !ok {
		return nil, fmt.Errorf("%w: remote asset %s not found", ErrRemoteNotFound, sha)
	}
	return e.downloadRemoteAsset(ctx, client, sha, info, onProgress)
}

// EnsureNodeAssets downloads any missing assets referenced by nodeID on demand
// (used when opening a node with deferred large assets). Progress and
// cancellation are forwarded to each per-asset FetchAsset stream.
func (e *Engine) EnsureNodeAssets(ctx context.Context, nodeID string, onProgress func(AssetFetchProgress)) error {
	if e == nil {
		return errors.New("websync: nil engine")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	node, err := e.vault.GetNode(ctx, nodeID)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	for {
		refs := e.vault.NodeReferencedAssetIDs(node)
		progressed := false
		for _, rawID := range refs {
			sha, nerr := vault.NormalizeAssetSHA256(rawID)
			if nerr != nil || seen[sha] {
				continue
			}
			seen[sha] = true
			progressed = true
			if _, err := e.FetchAsset(ctx, sha, onProgress); err != nil {
				return err
			}
		}
		if !progressed {
			break
		}
	}
	return nil
}

// RemoteAssetStates returns deferred remote-only asset states recorded locally.
func (e *Engine) RemoteAssetStates(ctx context.Context) ([]vault.RemoteAssetState, error) {
	if e == nil || e.vault == nil {
		return nil, errors.New("websync: nil engine")
	}
	return e.vault.ListRemoteAssetStates(ctx)
}

func (e *Engine) lookupRemoteAsset(ctx context.Context, client *Client, sha string) (remoteAssetEntry, bool) {
	if listing := e.remoteAssetDir(ctx, client, sha[:2]); len(listing) > 0 {
		if info, ok := listing[sha]; ok {
			return info, true
		}
	}
	if state, found, err := e.vault.GetRemoteAssetState(ctx, sha); err == nil && found && state.RemotePath != "" {
		return remoteAssetEntry{
			Name:         path.Base(state.RemotePath),
			Size:         state.ByteSize,
			LastModified: state.LastModified,
		}, true
	}
	return remoteAssetEntry{}, false
}

func (e *Engine) remoteAssetDir(ctx context.Context, client *Client, prefix string) map[string]remoteAssetEntry {
	e.mu.Lock()
	if cached, ok := e.remoteAssetDirs[prefix]; ok {
		cp := cached
		e.mu.Unlock()
		return cp
	}
	e.mu.Unlock()
	entries, err := client.Propfind(ctx, path.Join("assets", prefix)+"/", "1")
	out := make(map[string]remoteAssetEntry)
	if err == nil {
		for _, entry := range entries {
			if entry.IsCollection {
				continue
			}
			name := path.Base(strings.TrimRight(entry.Path, "/"))
			idx := strings.Index(name, ".")
			if idx <= 0 {
				continue
			}
			sha := name[:idx]
			if _, nerr := vault.NormalizeAssetSHA256(sha); nerr == nil {
				out[sha] = remoteAssetEntry{Name: name, Size: entry.Size, LastModified: entry.LastModified}
			}
		}
	}
	e.mu.Lock()
	e.remoteAssetDirs[prefix] = out
	e.mu.Unlock()
	return out
}

func (e *Engine) invalidateRemoteAssetDir(prefix string) {
	e.mu.Lock()
	delete(e.remoteAssetDirs, prefix)
	e.mu.Unlock()
}

// downloadRemoteAsset streams a remote asset into the vault. NoopCipher and
// future StreamingBlobCipher implementations stream into a temp file and only
// atomically rename after SHA-256 verification. The legacy whole-blob cipher
// path decrypts in memory as a Phase 1 compatibility fallback.
func (e *Engine) downloadRemoteAsset(ctx context.Context, client *Client, sha string, info remoteAssetEntry, onProgress func(AssetFetchProgress)) (*vault.AssetRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rel := path.Join("assets", sha[:2], info.Name)
	ext := assetExtensionFromRemoteName(sha, info.Name)
	stream, err := client.GetStream(ctx, rel)
	if err != nil {
		return nil, err
	}
	total := stream.ContentLength
	if total <= 0 {
		total = info.Size
	}
	if total <= 0 {
		if state, found, _ := e.vault.GetRemoteAssetState(ctx, sha); found {
			total = state.ByteSize
		}
	}
	prog := newProgressReader(ctx, sha, total, onProgress)
	reportDone := func(rec *vault.AssetRecord) {
		if onProgress == nil {
			return
		}
		done := prog.bytesRead()
		doneTotal := total
		if rec != nil && rec.ByteSize > 0 {
			doneTotal = rec.ByteSize
			done = rec.ByteSize
		}
		onProgress(AssetFetchProgress{AssetID: sha, BytesDownloaded: done, TotalBytes: doneTotal, Done: true})
	}

	var rec *vault.AssetRecord
	if _, isNoop := e.cipher.(vault.NoopCipher); isNoop {
		prog.attach(stream.Body)
		rec, err = e.vault.ImportVerifiedAssetFromReader(ctx, ext, sha, prog)
		_ = stream.Body.Close()
		if err != nil {
			return nil, err
		}
	} else if streamCipher, ok := e.cipher.(vault.StreamingBlobCipher); ok {
		pr, pw := io.Pipe()
		decDone := make(chan error, 1)
		go func() {
			prog.attach(stream.Body)
			derr := streamCipher.DecryptStream(pw, prog)
			_ = stream.Body.Close()
			_ = pw.CloseWithError(derr)
			decDone <- derr
		}()
		rec, err = e.vault.ImportVerifiedAssetFromReader(ctx, ext, sha, pr)
		_ = pr.CloseWithError(context.Canceled)
		if err != nil {
			<-decDone
			return nil, err
		}
		if derr := <-decDone; derr != nil {
			return nil, fmt.Errorf("websync: decrypt asset %s: %w", sha, derr)
		}
	} else {
		maxBytes := e.vault.MaxAssetBytes()
		limit := maxBytes + (1 << 20)
		raw, rerr := io.ReadAll(io.LimitReader(stream.Body, limit+1))
		_ = stream.Body.Close()
		if rerr != nil {
			return nil, fmt.Errorf("websync: read remote asset %s: %w", sha, rerr)
		}
		if int64(len(raw)) > limit {
			return nil, fmt.Errorf("%w: remote asset %s exceeds size limit", vault.ErrInvalidAsset, sha)
		}
		plain, derr := e.cipher.Decrypt(raw)
		if derr != nil {
			return nil, fmt.Errorf("websync: decrypt asset %s: %w", sha, derr)
		}
		rec, err = e.vault.ImportVerifiedAssetFromReader(ctx, ext, sha, bytes.NewReader(plain))
		if err != nil {
			return nil, err
		}
	}
	_ = e.vault.ClearRemoteAssetState(ctx, sha)
	e.vault.NotifyAssetAvailable(context.Background(), sha)
	reportDone(rec)
	return rec, nil
}

type progressReader struct {
	ctx        context.Context
	assetID    string
	total      int64
	done       int64
	onProgress func(AssetFetchProgress)
	r          io.Reader
}

func newProgressReader(ctx context.Context, assetID string, total int64, onProgress func(AssetFetchProgress)) *progressReader {
	return &progressReader{ctx: ctx, assetID: assetID, total: total, onProgress: onProgress}
}

func (p *progressReader) attach(r io.Reader) { p.r = r }

func (p *progressReader) bytesRead() int64 { return p.done }

func (p *progressReader) Read(buf []byte) (int, error) {
	if p.r == nil {
		return 0, errors.New("websync: progress reader not attached")
	}
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.r.Read(buf)
	if n > 0 {
		p.done += int64(n)
		if p.onProgress != nil {
			p.onProgress(AssetFetchProgress{AssetID: p.assetID, BytesDownloaded: p.done, TotalBytes: p.total})
		}
	}
	if err != nil && p.ctx.Err() != nil {
		return n, p.ctx.Err()
	}
	return n, err
}
