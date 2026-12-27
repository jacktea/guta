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

	"github.com/jacktea/guta/internal/vault"
)

// ObjectFetchProgress reports streaming on-demand download progress.
type ObjectFetchProgress struct {
	ObjectID        string `json:"object_id"`
	BytesDownloaded int64  `json:"bytes_downloaded"`
	TotalBytes      int64  `json:"total_bytes"`
	Done            bool   `json:"done,omitempty"`
}

type remoteObjectEntry struct {
	Name         string
	Size         int64
	LastModified time.Time
}

type objectUpload struct {
	sha  string
	rel  string
	ext  string
	mime string
}

// uploadReferencedObjects uploads every object referenced by the node using the
// unified Node.ReferencedObjectIDs contract without depending on business fields.
func (e *Engine) uploadReferencedObjects(ctx context.Context, client *Client, node *vault.Node) (int, error) {
	if node == nil {
		return 0, nil
	}
	refs := e.vault.NodeReferencedObjectIDs(node)
	var missing []objectUpload
	for _, rawID := range refs {
		sha, err := vault.NormalizeObjectSHA256(rawID)
		if err != nil {
			continue
		}
		rec, err := e.vault.GetObjectRecord(ctx, sha)
		if err != nil {
			continue
		}
		rel := path.Join(vault.ObjectsDirName, sha[:2], sha+"."+rec.Extension)
		head, herr := client.Head(ctx, rel)
		if herr != nil {
			return 0, herr
		}
		if head.Exists {
			continue
		}
		missing = append(missing, objectUpload{sha: sha, rel: rel, ext: rec.Extension, mime: rec.MediaType})
	}
	if len(missing) == 0 {
		return 0, nil
	}
	if err := client.EnsureCollection(ctx, vault.ObjectsDirName); err != nil {
		return 0, err
	}
	prefixes := make(map[string]bool)
	for _, m := range missing {
		prefixes[path.Join(vault.ObjectsDirName, m.sha[:2])] = true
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
	jobs := make(chan objectUpload)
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
				if err := e.uploadObject(ctx, client, job); err != nil {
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

// uploadObject streams one local object to WebDAV. NoopCipher streams the stored
// plaintext file directly with SHA-256 verification; future StreamingBlobCipher
// implementations can encrypt into a temp file and stream that; the legacy
// whole-blob BlobCipher path remains compatible by sealing in memory.
func (e *Engine) uploadObject(ctx context.Context, client *Client, job objectUpload) error {
	if _, isNoop := e.cipher.(vault.NoopCipher); isNoop {
		af, err := e.vault.OpenObject(ctx, job.sha)
		if err != nil {
			return fmt.Errorf("websync: read object %s: %w", job.sha, err)
		}
		defer func() { _ = af.Close() }()
		if af.File == nil {
			return fmt.Errorf("websync: open object %s: no seekable file handle", job.sha)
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
			return fmt.Errorf("websync: upload object %s: %w", job.sha, err)
		}
		if got := hex.EncodeToString(hasher.Sum(nil)); got != job.sha {
			return fmt.Errorf("websync: upload object %s checksum mismatch: local stream hashed %s", job.sha, got)
		}
		return nil
	}
	if streamCipher, ok := e.cipher.(vault.StreamingBlobCipher); ok {
		af, err := e.vault.OpenObject(ctx, job.sha)
		if err != nil {
			return fmt.Errorf("websync: read object %s: %w", job.sha, err)
		}
		defer func() { _ = af.Close() }()
		tmp, err := os.CreateTemp(e.vault.TempDir(), "upload-*.tmp")
		if err != nil {
			return fmt.Errorf("websync: temp encrypted object %s: %w", job.sha, err)
		}
		tmpName := tmp.Name()
		defer func() { _ = os.Remove(tmpName) }()
		if err := streamCipher.EncryptStream(tmp, af); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("websync: encrypt object %s: %w", job.sha, err)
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
			return fmt.Errorf("websync: upload object %s: %w", job.sha, perr)
		}
		return nil
	}
	// Legacy whole-blob BlobCipher path (Phase 1 E2EE seam fallback).
	_, plaintext, err := e.vault.ReadObjectBytes(ctx, job.sha)
	if err != nil {
		return fmt.Errorf("websync: read object %s: %w", job.sha, err)
	}
	sealed, err := e.cipher.Encrypt(plaintext)
	if err != nil {
		return fmt.Errorf("websync: encrypt object %s: %w", job.sha, err)
	}
	if _, err := client.Put(ctx, job.rel, sealed, "", job.mime); err != nil {
		return fmt.Errorf("websync: upload object %s: %w", job.sha, err)
	}
	return nil
}

// downloadReferencedObjects discovers dependent objects solely via
// Node.ReferencedObjectIDs(). Payloads for inline-reference document types
// (kdoc, markdown, or any adapter declaring HasInlineObjectRefs) are always
// eagerly fetched; other objects larger than LazyObjectThreshold are recorded
// as remote-only state and fetched on demand unless SyncAllOffline is enabled.
func (e *Engine) downloadReferencedObjects(ctx context.Context, client *Client, node *vault.Node) (int, error) {
	if node == nil {
		return 0, nil
	}
	visited := make(map[string]bool)
	deferred := 0
	var errs []error
	for {
		refs := e.vault.NodeReferencedObjectIDs(node)
		pending := false
		for _, rawID := range refs {
			sha, err := vault.NormalizeObjectSHA256(rawID)
			if err != nil {
				continue
			}
			if visited[sha] {
				continue
			}
			visited[sha] = true
			pending = true
			if _, err := e.vault.GetObjectRecord(ctx, sha); err == nil {
				continue
			}
			info, ok := e.lookupRemoteObject(ctx, client, sha)
			if !ok {
				continue
			}
			size := e.effectiveRemoteObjectSize(node, sha, info.Size)
			if !e.shouldAutoFetchObject(node, sha, size) {
				_, alreadyRecorded, _ := e.vault.GetRemoteObjectState(ctx, sha)
				ext := objectExtensionFromRemoteName(sha, info.Name)
				state := vault.RemoteObjectState{
					SHA256:       sha,
					Extension:    ext,
					MediaType:    objectMediaTypeForNode(node, sha, ext),
					ByteSize:     size,
					RemotePath:   path.Join(vault.ObjectsDirName, sha[:2], info.Name),
					LastModified: info.LastModified,
					RecordedAt:   e.clock.Now().UTC(),
				}
				if rerr := e.vault.RecordRemoteObjectState(ctx, state); rerr != nil {
					errs = append(errs, fmt.Errorf("websync: record remote-only object %s: %w", sha, rerr))
				}
				if !alreadyRecorded {
					deferred++
				}
				continue
			}
			if _, derr := e.downloadRemoteObject(ctx, client, sha, info, nil); derr != nil {
				if errors.Is(derr, ErrRemoteNotFound) || errors.Is(derr, vault.ErrNotFound) {
					continue
				}
				errs = append(errs, fmt.Errorf("websync: download object %s: %w", sha, derr))
			}
		}
		if !pending {
			break
		}
	}
	return deferred, errors.Join(errs...)
}

func (e *Engine) pullPendingNodeObjects(ctx context.Context, client *Client, local map[string]*vault.Node, res *Result, appendErr func(error)) {
	states, err := e.vault.ListRemoteObjectStates(ctx)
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
		deferred, derr := e.downloadReferencedObjects(ctx, client, node)
		res.ObjectsDeferred += deferred
		if derr != nil {
			appendErr(derr)
		}
	}
}

func (e *Engine) shouldAutoFetchObject(node *vault.Node, sha string, size int64) bool {
	if e.SyncAllOffline() {
		return true
	}
	if isInlineRefPayload(e.vault, node, sha) {
		return true
	}
	if size <= 0 {
		return true
	}
	return size <= e.LazyObjectThreshold()
}

func isInlineRefPayload(v *vault.Vault, node *vault.Node, sha string) bool {
	if node == nil || node.Payload == nil || node.Payload.ObjectID != sha {
		return false
	}
	dt := node.EffectiveDocType()
	if dt == vault.DocTypeKDoc || dt == vault.DocTypeMarkdown {
		return true
	}
	if v != nil {
		if adapter, ok := v.DocTypeAdapter(dt); ok && adapter.HasInlineObjectRefs {
			return true
		}
	}
	return false
}

func objectRefForNode(node *vault.Node, sha string) (vault.ObjectRef, bool) {
	if node == nil {
		return vault.ObjectRef{}, false
	}
	if node.Payload != nil && node.Payload.ObjectID == sha {
		return *node.Payload, true
	}
	if len(node.Sidecars) == 0 {
		return vault.ObjectRef{}, false
	}
	keys := make([]string, 0, len(node.Sidecars))
	for k := range node.Sidecars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ref := node.Sidecars[k]
		if ref.ObjectID == sha {
			return ref, true
		}
	}
	return vault.ObjectRef{}, false
}

func (e *Engine) effectiveRemoteObjectSize(node *vault.Node, sha string, remoteSize int64) int64 {
	if ref, ok := objectRefForNode(node, sha); ok && ref.ByteSize > 0 {
		if _, isNoop := e.cipher.(vault.NoopCipher); !isNoop || remoteSize <= 0 {
			return ref.ByteSize
		}
	}
	if remoteSize > 0 {
		return remoteSize
	}
	if ref, ok := objectRefForNode(node, sha); ok {
		return ref.ByteSize
	}
	return 0
}

func objectExtensionFromRemoteName(sha, name string) string {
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

func objectMediaTypeForNode(node *vault.Node, sha, ext string) string {
	if ref, ok := objectRefForNode(node, sha); ok && strings.TrimSpace(ref.MimeType) != "" {
		return ref.MimeType
	}
	if mt := mime.TypeByExtension("." + ext); mt != "" {
		if idx := strings.IndexByte(mt, ';'); idx >= 0 {
			mt = strings.TrimSpace(mt[:idx])
		}
		return mt
	}
	return ""
}

// FetchObject ensures one object is available locally, streaming it from the
// remote when needed with progress callbacks and ctx cancellation.
func (e *Engine) FetchObject(ctx context.Context, objectID string, onProgress func(ObjectFetchProgress)) (*vault.ObjectRecord, error) {
	if e == nil {
		return nil, errors.New("websync: nil engine")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sha, err := vault.NormalizeObjectSHA256(objectID)
	if err != nil {
		return nil, err
	}
	if rec, err := e.vault.GetObjectRecord(ctx, sha); err == nil {
		if onProgress != nil {
			onProgress(ObjectFetchProgress{ObjectID: sha, BytesDownloaded: rec.ByteSize, TotalBytes: rec.ByteSize, Done: true})
		}
		return &rec, nil
	}
	client, _, err := e.configuredClient(ctx)
	if err != nil {
		return nil, err
	}
	info, ok := e.lookupRemoteObject(ctx, client, sha)
	if !ok {
		e.invalidateRemoteObjectDir(sha[:2])
		info, ok = e.lookupRemoteObject(ctx, client, sha)
	}
	if !ok {
		return nil, fmt.Errorf("%w: remote object %s not found", ErrRemoteNotFound, sha)
	}
	return e.downloadRemoteObject(ctx, client, sha, info, onProgress)
}

// EnsureNodeObjects downloads any missing objects referenced by nodeID on demand
// (used when opening a node with deferred large objects). Progress and
// cancellation are forwarded to each per-object FetchObject stream.
func (e *Engine) EnsureNodeObjects(ctx context.Context, nodeID string, onProgress func(ObjectFetchProgress)) error {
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
		refs := e.vault.NodeReferencedObjectIDs(node)
		progressed := false
		for _, rawID := range refs {
			sha, nerr := vault.NormalizeObjectSHA256(rawID)
			if nerr != nil || seen[sha] {
				continue
			}
			seen[sha] = true
			progressed = true
			if _, err := e.FetchObject(ctx, sha, onProgress); err != nil {
				return err
			}
		}
		if !progressed {
			break
		}
	}
	return nil
}

// RemoteObjectStates returns deferred remote-only object states recorded locally.
func (e *Engine) RemoteObjectStates(ctx context.Context) ([]vault.RemoteObjectState, error) {
	if e == nil || e.vault == nil {
		return nil, errors.New("websync: nil engine")
	}
	return e.vault.ListRemoteObjectStates(ctx)
}

func (e *Engine) lookupRemoteObject(ctx context.Context, client *Client, sha string) (remoteObjectEntry, bool) {
	if listing := e.remoteObjectDir(ctx, client, sha[:2]); len(listing) > 0 {
		if info, ok := listing[sha]; ok {
			return info, true
		}
	}
	if state, found, err := e.vault.GetRemoteObjectState(ctx, sha); err == nil && found && state.RemotePath != "" {
		return remoteObjectEntry{
			Name:         path.Base(state.RemotePath),
			Size:         state.ByteSize,
			LastModified: state.LastModified,
		}, true
	}
	return remoteObjectEntry{}, false
}

func (e *Engine) remoteObjectDir(ctx context.Context, client *Client, prefix string) map[string]remoteObjectEntry {
	e.mu.Lock()
	if cached, ok := e.remoteObjectDirs[prefix]; ok {
		cp := cached
		e.mu.Unlock()
		return cp
	}
	e.mu.Unlock()
	entries, err := client.Propfind(ctx, path.Join(vault.ObjectsDirName, prefix)+"/", "1")
	out := make(map[string]remoteObjectEntry)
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
			if _, nerr := vault.NormalizeObjectSHA256(sha); nerr == nil {
				out[sha] = remoteObjectEntry{Name: name, Size: entry.Size, LastModified: entry.LastModified}
			}
		}
	}
	e.mu.Lock()
	e.remoteObjectDirs[prefix] = out
	e.mu.Unlock()
	return out
}

func (e *Engine) invalidateRemoteObjectDir(prefix string) {
	e.mu.Lock()
	delete(e.remoteObjectDirs, prefix)
	e.mu.Unlock()
}

// downloadRemoteObject streams a remote object into the vault. NoopCipher and
// future StreamingBlobCipher implementations stream into a temp file and only
// atomically rename after SHA-256 verification. The legacy whole-blob cipher
// path decrypts in memory as a Phase 1 compatibility fallback.
func (e *Engine) downloadRemoteObject(ctx context.Context, client *Client, sha string, info remoteObjectEntry, onProgress func(ObjectFetchProgress)) (*vault.ObjectRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rel := path.Join(vault.ObjectsDirName, sha[:2], info.Name)
	ext := objectExtensionFromRemoteName(sha, info.Name)
	stream, err := client.GetStream(ctx, rel)
	if err != nil {
		return nil, err
	}
	total := stream.ContentLength
	if total <= 0 {
		total = info.Size
	}
	if total <= 0 {
		if state, found, _ := e.vault.GetRemoteObjectState(ctx, sha); found {
			total = state.ByteSize
		}
	}
	prog := newProgressReader(ctx, sha, total, onProgress)
	reportDone := func(rec *vault.ObjectRecord) {
		if onProgress == nil {
			return
		}
		done := prog.bytesRead()
		doneTotal := total
		if rec != nil && rec.ByteSize > 0 {
			doneTotal = rec.ByteSize
			done = rec.ByteSize
		}
		onProgress(ObjectFetchProgress{ObjectID: sha, BytesDownloaded: done, TotalBytes: doneTotal, Done: true})
	}

	var rec *vault.ObjectRecord
	if _, isNoop := e.cipher.(vault.NoopCipher); isNoop {
		prog.attach(stream.Body)
		rec, err = e.vault.ImportVerifiedObjectFromReader(ctx, ext, sha, prog)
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
		rec, err = e.vault.ImportVerifiedObjectFromReader(ctx, ext, sha, pr)
		_ = pr.CloseWithError(context.Canceled)
		if err != nil {
			<-decDone
			return nil, err
		}
		if derr := <-decDone; derr != nil {
			return nil, fmt.Errorf("websync: decrypt object %s: %w", sha, derr)
		}
	} else {
		maxBytes := e.vault.MaxObjectBytes()
		limit := maxBytes + (1 << 20)
		raw, rerr := io.ReadAll(io.LimitReader(stream.Body, limit+1))
		_ = stream.Body.Close()
		if rerr != nil {
			return nil, fmt.Errorf("websync: read remote object %s: %w", sha, rerr)
		}
		if int64(len(raw)) > limit {
			return nil, fmt.Errorf("%w: remote object %s exceeds size limit", vault.ErrInvalidObject, sha)
		}
		plain, derr := e.cipher.Decrypt(raw)
		if derr != nil {
			return nil, fmt.Errorf("websync: decrypt object %s: %w", sha, derr)
		}
		rec, err = e.vault.ImportVerifiedObjectFromReader(ctx, ext, sha, bytes.NewReader(plain))
		if err != nil {
			return nil, err
		}
	}
	_ = e.vault.ClearRemoteObjectState(ctx, sha)
	e.vault.NotifyObjectAvailable(context.Background(), sha)
	reportDone(rec)
	return rec, nil
}

type progressReader struct {
	ctx        context.Context
	objectID   string
	total      int64
	done       int64
	onProgress func(ObjectFetchProgress)
	r          io.Reader
}

func newProgressReader(ctx context.Context, objectID string, total int64, onProgress func(ObjectFetchProgress)) *progressReader {
	return &progressReader{ctx: ctx, objectID: objectID, total: total, onProgress: onProgress}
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
			p.onProgress(ObjectFetchProgress{ObjectID: p.objectID, BytesDownloaded: p.done, TotalBytes: p.total})
		}
	}
	if err != nil && p.ctx.Err() != nil {
		return n, p.ctx.Err()
	}
	return n, err
}
