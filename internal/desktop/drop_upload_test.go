package desktop_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
)

func TestHostBridgeStreamedDroppedUploadChunksAndCleansTemp(t *testing.T) {
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	root := filepath.Join(t.TempDir(), "vault")
	if _, err := state.CreateVault(ctx, root); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer state.CloseVault()
	bridge := desktop.NewHostBridge(state, "")
	v := state.App().ActiveVault()

	// > 16MB payload streamed in bounded chunks.
	const totalSize = 17 << 20
	payload := bytes.Repeat([]byte("guta-stream-"), totalSize/len("guta-stream-")+1)[:totalSize]
	const chunkSize = 1 << 20

	session, err := bridge.BeginDroppedFileUpload(ctx, desktop.BeginDroppedFileUploadRequest{
		Filename: "large-dropped.pdf", MediaType: "application/pdf",
	})
	if err != nil {
		t.Fatalf("BeginDroppedFileUpload: %v", err)
	}
	if session.UploadID == "" || session.Filename != "large-dropped.pdf" {
		t.Fatalf("upload session = %+v", session)
	}
	uploadDir := filepath.Join(v.TempDir(), "drop-uploads")
	entriesBefore, err := os.ReadDir(uploadDir)
	if err != nil || len(entriesBefore) != 1 {
		t.Fatalf("expected one temp upload file before chunks: entries=%v err=%v", entriesBefore, err)
	}

	for offset := 0; offset < len(payload); offset += chunkSize {
		end := offset + chunkSize
		if end > len(payload) {
			end = len(payload)
		}
		status, err := bridge.AppendDroppedFileChunk(ctx, desktop.AppendDroppedFileChunkRequest{
			UploadID:   session.UploadID,
			DataBase64: base64.StdEncoding.EncodeToString(payload[offset:end]),
		})
		if err != nil {
			t.Fatalf("AppendDroppedFileChunk(offset=%d): %v", offset, err)
		}
		if status.BytesReceived != int64(end) {
			t.Fatalf("BytesReceived = %d, want %d", status.BytesReceived, end)
		}
		if offset == 0 {
			// Chunk is written to disk incrementally before finish.
			info, statErr := os.Stat(filepath.Join(uploadDir, entriesBefore[0].Name()))
			if statErr != nil || info.Size() != int64(end) {
				t.Fatalf("temp upload size after first chunk = %+v err=%v, want %d", info, statErr, end)
			}
		}
	}

	res, err := bridge.FinishDroppedFileUpload(ctx, desktop.FinishDroppedFileUploadRequest{UploadID: session.UploadID})
	if err != nil {
		t.Fatalf("FinishDroppedFileUpload: %v", err)
	}
	if len(res.NodeIDs) != 1 || len(res.Errors) != 0 {
		t.Fatalf("FinishDroppedFileUpload result = %+v", res)
	}
	node, err := state.App().GetNode(ctx, res.NodeIDs[0])
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	wantSHA := vault.SumSHA256Hex(payload)
	if node.EffectiveDocType() != vault.DocTypeFile || node.Payload == nil ||
		node.Payload.ObjectID != wantSHA || node.Payload.ByteSize != int64(totalSize) ||
		node.Payload.Filename != "large-dropped.pdf" || node.Payload.MimeType != "application/pdf" {
		t.Fatalf("streamed dropped node = %+v payload=%+v", node, node.Payload)
	}
	_, stored, err := v.ReadObjectBytes(ctx, wantSHA)
	if err != nil || !bytes.Equal(stored, payload) {
		t.Fatalf("streamed asset mismatch: len=%d err=%v", len(stored), err)
	}
	if entries, err := os.ReadDir(uploadDir); err != nil || len(entries) != 0 {
		t.Fatalf("temp upload not cleaned after finish: entries=%v err=%v", entries, err)
	}

	// Failed chunk appends abort and clean up their temp files.
	bad, err := bridge.BeginDroppedFileUpload(ctx, desktop.BeginDroppedFileUploadRequest{
		Filename: "bad.pdf", MediaType: "application/pdf",
	})
	if err != nil {
		t.Fatalf("BeginDroppedFileUpload(bad): %v", err)
	}
	if _, err := bridge.AppendDroppedFileChunk(ctx, desktop.AppendDroppedFileChunkRequest{
		UploadID: bad.UploadID, DataBase64: "!!!!",
	}); err == nil {
		t.Fatalf("expected invalid base64 chunk error")
	}
	if entries, err := os.ReadDir(uploadDir); err != nil || len(entries) != 0 {
		t.Fatalf("temp upload not cleaned after failed append: entries=%v err=%v", entries, err)
	}
	if _, err := bridge.AppendDroppedFileChunk(ctx, desktop.AppendDroppedFileChunkRequest{
		UploadID: bad.UploadID, DataBase64: base64.StdEncoding.EncodeToString([]byte("x")),
	}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("append after failed session err = %v, want not found", err)
	}

	// Cancel removes an in-progress upload.
	cancelSession, err := bridge.BeginDroppedFileUpload(ctx, desktop.BeginDroppedFileUploadRequest{
		Filename: "cancel.md", MediaType: "text/markdown",
	})
	if err != nil {
		t.Fatalf("BeginDroppedFileUpload(cancel): %v", err)
	}
	if err := bridge.CancelDroppedFileUpload(ctx, desktop.CancelDroppedFileUploadRequest{UploadID: cancelSession.UploadID}); err != nil {
		t.Fatalf("CancelDroppedFileUpload: %v", err)
	}
	if entries, err := os.ReadDir(uploadDir); err != nil || len(entries) != 0 {
		t.Fatalf("temp upload not cleaned after cancel: entries=%v err=%v", entries, err)
	}
}
