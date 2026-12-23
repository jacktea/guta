package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
)

// MaxDroppedUploadChunkBytes bounds one base64 decoded drop-upload chunk so
// memory stays constant while a large file streams from the WebView to disk.
const MaxDroppedUploadChunkBytes = 4 << 20

type droppedFileInfo struct {
	name     string
	mimeType string
	docType  vault.DocType
	title    string
}

func resolveDroppedFileInfo(rawFilename, declaredMediaType string) (droppedFileInfo, error) {
	name := strings.TrimSpace(filepath.Base(rawFilename))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return droppedFileInfo{}, errors.New("invalid filename")
	}
	declared := strings.TrimSpace(declaredMediaType)
	mimeType := declared
	if mimeType == "" {
		mimeType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	docType := vault.DocTypeFile
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown"):
		docType = vault.DocTypeMarkdown
		if declared == "" {
			mimeType = "text/markdown"
		}
	case strings.HasSuffix(lower, ".drawing.json"):
		docType = vault.DocTypeDrawing
		if declared == "" {
			mimeType = "application/vnd.drawing-board.view+json"
		}
	}
	title := strings.TrimSuffix(name, filepath.Ext(name))
	if strings.HasSuffix(strings.ToLower(name), ".drawing.json") {
		title = strings.TrimSuffix(name, ".drawing.json")
	}
	if title == "" {
		title = name
	}
	return droppedFileInfo{
		name:     name,
		mimeType: mimeType,
		docType:  docType,
		title:    title,
	}, nil
}

// createDroppedNodeFromReader creates the first-class node for one dropped file
// using streaming asset storage for markdown and generic file nodes.
func (st *ShellState) createDroppedNodeFromReader(ctx context.Context, v *vault.Vault, info droppedFileInfo, r io.Reader) (string, error) {
	if info.docType == vault.DocTypeDrawing {
		maxBytes := v.MaxObjectBytes()
		data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
		if err != nil {
			return "", err
		}
		if int64(len(data)) > maxBytes {
			return "", fmt.Errorf("%w: size exceeds %d bytes", vault.ErrInvalidObject, maxBytes)
		}
		node, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
			Title:      info.title,
			Filename:   info.name,
			SchemaData: data,
		})
		if err != nil {
			return "", err
		}
		return node.ID, nil
	}
	rec, err := v.StoreBlobObjectFromReader(ctx, info.name, info.mimeType, r)
	if err != nil {
		return "", err
	}
	node, err := st.app.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: info.docType,
		Title:   info.title,
		Payload: &vault.ObjectRef{
			ObjectID: rec.SHA256,
			Filename: info.name,
			MimeType: rec.MediaType,
			ByteSize: rec.ByteSize,
		},
	})
	if err != nil {
		return "", err
	}
	return node.ID, nil
}

type droppedFileUpload struct {
	id   string
	info droppedFileInfo
	path string
	file *os.File
	size int64
}

// DroppedFileUploadSession identifies an in-progress streamed dropped-file upload.
type DroppedFileUploadSession struct {
	UploadID  string `json:"upload_id"`
	Filename  string `json:"filename"`
	MediaType string `json:"media_type"`
}

// BeginDroppedFileUploadRequest starts one streamed drop upload session.
type BeginDroppedFileUploadRequest struct {
	Filename  string `json:"filename"`
	MediaType string `json:"media_type"`
}

// AppendDroppedFileChunkRequest carries one base64 chunk for an upload session.
type AppendDroppedFileChunkRequest struct {
	UploadID   string `json:"upload_id"`
	DataBase64 string `json:"data_base64"`
}

// DroppedFileUploadStatus reports how many bytes have been written to disk.
type DroppedFileUploadStatus struct {
	UploadID      string `json:"upload_id"`
	BytesReceived int64  `json:"bytes_received"`
}

// FinishDroppedFileUploadRequest finalizes an upload session into a node.
type FinishDroppedFileUploadRequest struct {
	UploadID string `json:"upload_id"`
}

// CancelDroppedFileUploadRequest aborts and cleans up an upload session.
type CancelDroppedFileUploadRequest struct {
	UploadID string `json:"upload_id"`
}

func (st *ShellState) droppedUploadDir(v *vault.Vault) string {
	return filepath.Join(v.TempDir(), "drop-uploads")
}

// BeginDroppedFileUpload creates a temp file and upload session under the active
// vault's runtime temp directory.
func (b *HostBridge) BeginDroppedFileUpload(ctx context.Context, req BeginDroppedFileUploadRequest) (DroppedFileUploadSession, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return DroppedFileUploadSession{}, errors.New("desktop: missing shell state")
	}
	v := b.state.app.ActiveVault()
	if v == nil {
		return DroppedFileUploadSession{}, app.ErrNoActiveVault
	}
	info, err := resolveDroppedFileInfo(req.Filename, req.MediaType)
	if err != nil {
		return DroppedFileUploadSession{}, err
	}
	dir := b.state.droppedUploadDir(v)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return DroppedFileUploadSession{}, fmt.Errorf("desktop: create dropped upload dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "drop-*.upload")
	if err != nil {
		return DroppedFileUploadSession{}, fmt.Errorf("desktop: create dropped upload temp: %w", err)
	}
	id, err := vault.NewID(time.Now().UTC())
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return DroppedFileUploadSession{}, fmt.Errorf("desktop: generate upload id: %w", err)
	}
	id = "drop_" + id
	upload := &droppedFileUpload{
		id:   id,
		info: info,
		path: tmp.Name(),
		file: tmp,
	}
	ph := b.state.pluginHostState()
	ph.mu.Lock()
	if ph.uploads == nil {
		ph.uploads = map[string]*droppedFileUpload{}
	}
	ph.uploads[id] = upload
	ph.mu.Unlock()
	return DroppedFileUploadSession{
		UploadID:  id,
		Filename:  info.name,
		MediaType: info.mimeType,
	}, nil
}

func removeDroppedUploadLocked(ph *pluginHostState, uploadID string) {
	if ph == nil || ph.uploads == nil {
		return
	}
	upload := ph.uploads[uploadID]
	if upload == nil {
		return
	}
	delete(ph.uploads, uploadID)
	if upload.file != nil {
		_ = upload.file.Close()
		upload.file = nil
	}
	if upload.path != "" {
		_ = os.Remove(upload.path)
	}
}

// AppendDroppedFileChunk decodes a bounded chunk and appends it to the upload's
// temp file. Failures abort and clean up the session.
func (b *HostBridge) AppendDroppedFileChunk(_ context.Context, req AppendDroppedFileChunkRequest) (DroppedFileUploadStatus, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return DroppedFileUploadStatus{}, errors.New("desktop: missing shell state")
	}
	uploadID := strings.TrimSpace(req.UploadID)
	if uploadID == "" {
		return DroppedFileUploadStatus{}, errors.New("desktop: missing upload id")
	}
	encoded := strings.TrimSpace(req.DataBase64)
	if encoded == "" {
		return DroppedFileUploadStatus{}, fmt.Errorf("%w: missing chunk data", vault.ErrInvalidObject)
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		ph := b.state.pluginHostState()
		ph.mu.Lock()
		removeDroppedUploadLocked(ph, uploadID)
		ph.mu.Unlock()
		return DroppedFileUploadStatus{}, fmt.Errorf("%w: invalid base64", vault.ErrInvalidObject)
	}
	if len(data) == 0 {
		return DroppedFileUploadStatus{UploadID: uploadID}, nil
	}
	if len(data) > MaxDroppedUploadChunkBytes {
		ph := b.state.pluginHostState()
		ph.mu.Lock()
		removeDroppedUploadLocked(ph, uploadID)
		ph.mu.Unlock()
		return DroppedFileUploadStatus{}, fmt.Errorf("%w: chunk exceeds %d bytes", vault.ErrInvalidObject, MaxDroppedUploadChunkBytes)
	}
	v := b.state.app.ActiveVault()
	ph := b.state.pluginHostState()
	ph.mu.Lock()
	defer ph.mu.Unlock()
	upload := ph.uploads[uploadID]
	if upload == nil || upload.file == nil {
		return DroppedFileUploadStatus{}, errors.New("desktop: dropped file upload not found")
	}
	if v != nil && upload.size+int64(len(data)) > v.MaxObjectBytes() {
		removeDroppedUploadLocked(ph, uploadID)
		return DroppedFileUploadStatus{}, fmt.Errorf("%w: size exceeds %d bytes", vault.ErrInvalidObject, v.MaxObjectBytes())
	}
	n, werr := upload.file.Write(data)
	if werr != nil {
		removeDroppedUploadLocked(ph, uploadID)
		return DroppedFileUploadStatus{}, fmt.Errorf("desktop: write dropped upload chunk: %w", werr)
	}
	upload.size += int64(n)
	return DroppedFileUploadStatus{UploadID: uploadID, BytesReceived: upload.size}, nil
}

// FinishDroppedFileUpload finalizes a streamed drop upload into a first-class
// node using the streaming asset store, removing the temp file afterwards.
func (b *HostBridge) FinishDroppedFileUpload(ctx context.Context, req FinishDroppedFileUploadRequest) (ImportDroppedFilesResult, error) {
	if b == nil || b.state == nil || b.state.app == nil {
		return ImportDroppedFilesResult{}, errors.New("desktop: missing shell state")
	}
	st := b.state
	v := st.app.ActiveVault()
	if v == nil {
		return ImportDroppedFilesResult{}, app.ErrNoActiveVault
	}
	uploadID := strings.TrimSpace(req.UploadID)
	if uploadID == "" {
		return ImportDroppedFilesResult{}, errors.New("desktop: missing upload id")
	}
	ph := st.pluginHostState()
	ph.mu.Lock()
	upload := ph.uploads[uploadID]
	if upload == nil {
		ph.mu.Unlock()
		return ImportDroppedFilesResult{}, errors.New("desktop: dropped file upload not found")
	}
	delete(ph.uploads, uploadID)
	ph.mu.Unlock()
	if upload.file != nil {
		_ = upload.file.Close()
		upload.file = nil
	}
	defer func() { _ = os.Remove(upload.path) }()

	f, err := os.Open(upload.path)
	if err != nil {
		return ImportDroppedFilesResult{}, fmt.Errorf("desktop: open dropped upload: %w", err)
	}
	defer func() { _ = f.Close() }()
	var res ImportDroppedFilesResult
	nodeID, err := st.createDroppedNodeFromReader(ctx, v, upload.info, f)
	if err != nil {
		res.Errors = append(res.Errors, upload.info.name+": "+err.Error())
		st.setStatus("Dropped file import failed: " + res.Errors[0])
		return res, nil
	}
	res.NodeIDs = append(res.NodeIDs, nodeID)
	status := fmt.Sprintf("Imported %d dropped file(s)", len(res.NodeIDs))
	_ = st.refresh(ctx, res.NodeIDs[0], status)
	return res, nil
}

// CancelDroppedFileUpload aborts an upload and deletes its temp file.
func (b *HostBridge) CancelDroppedFileUpload(_ context.Context, req CancelDroppedFileUploadRequest) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	ph := b.state.pluginHostState()
	ph.mu.Lock()
	removeDroppedUploadLocked(ph, strings.TrimSpace(req.UploadID))
	ph.mu.Unlock()
	return nil
}

func (st *ShellState) cancelAllDroppedUploads() {
	if st == nil {
		return
	}
	ph := st.pluginHostState()
	ph.mu.Lock()
	for id := range ph.uploads {
		removeDroppedUploadLocked(ph, id)
	}
	ph.mu.Unlock()
}
