package websync_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
	"github.com/jacktea/gota/internal/websync/webtest"
)

func openPeerEngine(t *testing.T, sourceVault *vault.Vault, srvURL string, opts ...func(*websync.Options)) (*vault.Vault, *websync.Engine) {
	t.Helper()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "peer-vault")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir peer: %v", err)
	}
	rawMeta, err := os.ReadFile(filepath.Join(sourceVault.Root(), vault.VaultMetaFilename))
	if err != nil {
		t.Fatalf("read source vault.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, vault.VaultMetaFilename), rawMeta, 0o644); err != nil {
		t.Fatalf("write peer vault.json: %v", err)
	}
	v, err := vault.OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault peer: %v", err)
	}
	o := websync.Options{Vault: v, SecretStore: secretstore.NewMemoryStore()}
	for _, fn := range opts {
		fn(&o)
	}
	eng, err := websync.NewEngine(o)
	if err != nil {
		t.Fatalf("NewEngine peer: %v", err)
	}
	t.Cleanup(func() {
		_ = eng.Close()
		_ = v.Close()
	})
	if _, err := eng.Configure(ctx, websync.WebDAVSettings{RemoteURL: srvURL}); err != nil {
		t.Fatalf("Configure peer: %v", err)
	}
	return v, eng
}

func assetRelPath(sha, ext string) string {
	return "assets/" + sha[:2] + "/" + sha + "." + ext
}

func TestSyncUploadsAndDownloadsAllDocumentTypeAssetReferences(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)

	// Markdown blob + image linked from markdown text.
	mdImageBytes := pngBytes(t, 9, 8, 7)
	mdImage, err := f.vault.StoreAsset(ctx, "md-img.png", "image/png", mdImageBytes)
	if err != nil {
		t.Fatalf("StoreAsset(mdImage): %v", err)
	}
	mdBytes := []byte("# Notes\n\n![pic](kdoc://asset/" + mdImage.SHA256 + ")\n")
	mdBlob, err := f.vault.StoreBlobAsset(ctx, "notes.md", "text/markdown", mdBytes)
	if err != nil {
		t.Fatalf("StoreBlobAsset(md): %v", err)
	}
	mdNode, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeMarkdown, Title: "Markdown",
		Blob: &vault.NodeBlob{AssetID: mdBlob.SHA256, Filename: "notes.md", MimeType: "text/markdown", ByteSize: mdBlob.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode(markdown): %v", err)
	}

	// Drawing blob + preview SVG/PNG.
	drawingBytes := []byte(`{"version":1,"nodes":[]}`)
	drawingBlob, err := f.vault.StoreBlobAsset(ctx, "arch.drawing.json", "application/vnd.drawing-board.view+json", drawingBytes)
	if err != nil {
		t.Fatalf("StoreBlobAsset(drawing): %v", err)
	}
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`)
	svgBlob, err := f.vault.StoreBlobAsset(ctx, "arch.svg", "image/svg+xml", svgBytes)
	if err != nil {
		t.Fatalf("StoreBlobAsset(svg): %v", err)
	}
	previewPNG, err := f.vault.StoreAsset(ctx, "arch.png", "image/png", pngBytes(t, 3, 4, 5))
	if err != nil {
		t.Fatalf("StoreAsset(previewPNG): %v", err)
	}
	drawingNode, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeDrawing, Title: "Drawing",
		Blob:              &vault.NodeBlob{AssetID: drawingBlob.SHA256, Filename: "arch.drawing.json", MimeType: "application/vnd.drawing-board.view+json", ByteSize: drawingBlob.ByteSize},
		PreviewSVGAssetID: svgBlob.SHA256,
		PreviewPNGAssetID: previewPNG.SHA256,
	})
	if err != nil {
		t.Fatalf("CreateNode(drawing): %v", err)
	}

	// File blob + annotations sidecar.
	pdfBytes := []byte("%PDF-1.4\nsmall pdf\n")
	pdfBlob, err := f.vault.StoreBlobAsset(ctx, "paper.pdf", "application/pdf", pdfBytes)
	if err != nil {
		t.Fatalf("StoreBlobAsset(pdf): %v", err)
	}
	annBytes := []byte(`{"annotations":[{"id":"a1","page":1}]}`)
	annBlob, err := f.vault.StoreBlobAsset(ctx, "paper.annotations.json", "application/json", annBytes)
	if err != nil {
		t.Fatalf("StoreBlobAsset(ann): %v", err)
	}
	fileNode, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Paper",
		Blob:               &vault.NodeBlob{AssetID: pdfBlob.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfBlob.ByteSize},
		AnnotationsAssetID: annBlob.SHA256,
	})
	if err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}

	// KDoc embedded drawing assets.
	embSchemaBytes := []byte(`{"version":1,"nodes":[{"id":"n1"}]}`)
	embSchema, _ := f.vault.StoreBlobAsset(ctx, "emb.json", "application/json", embSchemaBytes)
	embSVG, _ := f.vault.StoreBlobAsset(ctx, "emb.svg", "image/svg+xml", []byte(`<svg/>`))
	embPNG, _ := f.vault.StoreAsset(ctx, "emb.png", "image/png", pngBytes(t, 7, 7, 7))
	kdocNode, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, Title: "KDoc Embedded",
		Kdoc: testKDoc("embedded drawing"),
		EmbeddedDrawings: map[string]vault.EmbeddedDrawing{
			"drw#1": {Title: "E", SchemaAssetID: embSchema.SHA256, SVGAssetID: embSVG.SHA256, PNGAssetID: embPNG.SHA256},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(kdoc): %v", err)
	}

	res := f.sync(t, websync.TriggerManual)
	if res.Pushed != 4 || res.AssetsDeferred != 0 {
		t.Fatalf("initial sync result = %+v, want 4 node pushes and no deferred assets", res)
	}
	wantAssets := []string{
		mdImage.SHA256, mdBlob.SHA256,
		drawingBlob.SHA256, svgBlob.SHA256, previewPNG.SHA256,
		pdfBlob.SHA256, annBlob.SHA256,
		embSchema.SHA256, embSVG.SHA256, embPNG.SHA256,
	}
	for _, sha := range wantAssets {
		if !f.server.Exists(assetRelPath(sha, "png")) && !f.server.Exists(assetRelPath(sha, "md")) &&
			!f.server.Exists(assetRelPath(sha, "json")) && !f.server.Exists(assetRelPath(sha, "svg")) &&
			!f.server.Exists(assetRelPath(sha, "pdf")) {
			t.Fatalf("remote asset %s missing after upload", sha)
		}
	}

	vB, engB := openPeerEngine(t, f.vault, f.server.URL())
	resB, err := engB.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("peer sync: %v", err)
	}
	if resB.Pulled != 4 || resB.AssetsDeferred != 0 {
		t.Fatalf("peer sync result = %+v, want 4 pulled nodes and all small assets fetched", resB)
	}
	for _, sha := range wantAssets {
		if !vB.HasLocalAsset(ctx, sha) {
			t.Fatalf("peer missing downloaded asset %s", sha)
		}
	}
	gotPDF, gotBytes, err := vB.ReadAssetBytes(ctx, pdfBlob.SHA256)
	if err != nil || gotPDF.SHA256 != pdfBlob.SHA256 || !bytes.Equal(gotBytes, pdfBytes) {
		t.Fatalf("peer PDF asset = %+v err=%v", gotPDF, err)
	}
	gotMD, err := vB.GetNode(ctx, mdNode.ID)
	if err != nil {
		t.Fatalf("peer GetNode(markdown): %v", err)
	}
	refs := vB.NodeReferencedAssetIDs(gotMD)
	foundImage := false
	for _, sha := range refs {
		if sha == mdImage.SHA256 {
			foundImage = true
		}
	}
	if !foundImage {
		t.Fatalf("peer markdown refs %v missing image %s", refs, mdImage.SHA256)
	}
	if _, err := vB.GetNode(ctx, drawingNode.ID); err != nil {
		t.Fatalf("peer drawing node missing: %v", err)
	}
	if _, err := vB.GetNode(ctx, fileNode.ID); err != nil {
		t.Fatalf("peer file node missing: %v", err)
	}
	if _, err := vB.GetNode(ctx, kdocNode.ID); err != nil {
		t.Fatalf("peer kdoc node missing: %v", err)
	}
}

func TestLazyAssetFetchDefersLargeAssetAndFetchesOnDemandWithProgress(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)

	pdfData := make([]byte, (6<<20)+123)
	copy(pdfData, []byte("%PDF-1.7\n"))
	for i := 16; i < len(pdfData); i += 97 {
		pdfData[i] = byte((i / 97) % 251)
	}
	pdfRec, err := f.vault.StoreBlobAsset(ctx, "big.pdf", "application/pdf", pdfData)
	if err != nil {
		t.Fatalf("StoreBlobAsset(big pdf): %v", err)
	}
	annRec, err := f.vault.StoreBlobAsset(ctx, "big.annotations.json", "application/json", []byte(`{"annotations":[]}`))
	if err != nil {
		t.Fatalf("StoreBlobAsset(annotations): %v", err)
	}
	fileNode, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Big PDF",
		Blob:               &vault.NodeBlob{AssetID: pdfRec.SHA256, Filename: "big.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
		AnnotationsAssetID: annRec.SHA256,
	})
	if err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}
	res := f.sync(t, websync.TriggerManual)
	if res.Pushed != 1 || res.AssetsUploaded != 2 {
		t.Fatalf("upload sync result = %+v", res)
	}
	remoteRaw, ok := f.server.Data(assetRelPath(pdfRec.SHA256, "pdf"))
	if !ok || !bytes.Equal(remoteRaw, pdfData) {
		t.Fatalf("remote large pdf missing or altered: exists=%v len=%d", ok, len(remoteRaw))
	}

	vB, engB := openPeerEngine(t, f.vault, f.server.URL())
	resB, err := engB.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("peer sync: %v", err)
	}
	if resB.Pulled != 1 || resB.AssetsDeferred != 1 {
		t.Fatalf("peer sync result = %+v, want node pulled and 1 large asset deferred", resB)
	}
	if vB.HasLocalAsset(ctx, pdfRec.SHA256) {
		t.Fatalf("large PDF was hot-pulled despite Lazy Asset Fetch threshold")
	}
	if !vB.HasLocalAsset(ctx, annRec.SHA256) {
		t.Fatalf("small annotations sidecar was not hot-pulled")
	}
	state, found, err := vB.GetRemoteAssetState(ctx, pdfRec.SHA256)
	if err != nil || !found {
		t.Fatalf("remote-only state missing found=%v err=%v", found, err)
	}
	if state.ByteSize != int64(len(pdfData)) || state.Extension != "pdf" || state.MediaType != "application/pdf" ||
		state.RemotePath != assetRelPath(pdfRec.SHA256, "pdf") {
		t.Fatalf("remote-only state = %+v", state)
	}
	if _, err := vB.GetNode(ctx, fileNode.ID); err != nil {
		t.Fatalf("peer node envelope missing: %v", err)
	}

	var (
		progressCalls   int32
		sawIntermediate int32
		sawDone         int32
		totalBytes      int64
	)
	err = engB.EnsureNodeAssets(ctx, fileNode.ID, func(p websync.AssetFetchProgress) {
		if p.AssetID != pdfRec.SHA256 {
			return
		}
		atomic.AddInt32(&progressCalls, 1)
		if p.TotalBytes > totalBytes {
			totalBytes = p.TotalBytes
		}
		if p.Done {
			atomic.StoreInt32(&sawDone, 1)
		} else if p.BytesDownloaded > 0 && p.BytesDownloaded < int64(len(pdfData)) {
			atomic.StoreInt32(&sawIntermediate, 1)
		}
	})
	if err != nil {
		t.Fatalf("EnsureNodeAssets: %v", err)
	}
	if atomic.LoadInt32(&progressCalls) < 2 || atomic.LoadInt32(&sawIntermediate) != 1 || atomic.LoadInt32(&sawDone) != 1 {
		t.Fatalf("progress callbacks = %d intermediate=%d done=%d", progressCalls, sawIntermediate, sawDone)
	}
	if totalBytes != int64(len(pdfData)) {
		t.Fatalf("progress total = %d, want %d", totalBytes, len(pdfData))
	}
	if !vB.HasLocalAsset(ctx, pdfRec.SHA256) {
		t.Fatalf("large PDF not stored after on-demand fetch")
	}
	_, gotData, err := vB.ReadAssetBytes(ctx, pdfRec.SHA256)
	if err != nil || !bytes.Equal(gotData, pdfData) {
		t.Fatalf("on-demand fetched bytes mismatch err=%v len=%d", err, len(gotData))
	}
	if _, found, err := vB.GetRemoteAssetState(ctx, pdfRec.SHA256); err != nil || found {
		t.Fatalf("remote-only state not cleared after fetch: found=%v err=%v", found, err)
	}
	states, err := engB.RemoteAssetStates(ctx)
	if err != nil || len(states) != 0 {
		t.Fatalf("RemoteAssetStates = %+v err=%v, want empty", states, err)
	}
}

func TestLazyAssetThresholdConfigSyncAllOfflineAndCancellation(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)

	data := bytes.Repeat([]byte("A"), 4096)
	rec, err := f.vault.StoreBlobAsset(ctx, "mid.pdf", "application/pdf", data)
	if err != nil {
		t.Fatalf("StoreBlobAsset: %v", err)
	}
	node, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Mid PDF",
		Blob: &vault.NodeBlob{AssetID: rec.SHA256, Filename: "mid.pdf", MimeType: "application/pdf", ByteSize: rec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode(file): %v", err)
	}
	if res := f.sync(t, websync.TriggerManual); res.AssetsUploaded != 1 {
		t.Fatalf("upload result = %+v", res)
	}

	vB, engB := openPeerEngine(t, f.vault, f.server.URL())
	if err := engB.SetLazyAssetThreshold(ctx, 1024); err != nil {
		t.Fatalf("SetLazyAssetThreshold: %v", err)
	}
	if got := engB.LazyAssetThreshold(); got != 1024 {
		t.Fatalf("LazyAssetThreshold = %d, want 1024", got)
	}
	if engB.SyncAllOffline() {
		t.Fatalf("SyncAllOffline default = true, want false")
	}
	res, err := engB.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("sync with custom threshold: %v", err)
	}
	if res.AssetsDeferred != 1 || vB.HasLocalAsset(ctx, rec.SHA256) {
		t.Fatalf("custom threshold sync = %+v local=%v, want deferred", res, vB.HasLocalAsset(ctx, rec.SHA256))
	}

	// Sync-all-offline toggle pulls deferred assets automatically.
	if err := engB.SetSyncAllOffline(ctx, true); err != nil {
		t.Fatalf("SetSyncAllOffline: %v", err)
	}
	if !engB.SyncAllOffline() {
		t.Fatalf("SyncAllOffline = false after enable")
	}
	rawCfg, err := os.ReadFile(filepath.Join(vB.RuntimeDir(), websync.SyncConfigFilename))
	if err != nil || !bytes.Contains(rawCfg, []byte(`"sync_all_offline": true`)) {
		t.Fatalf("persisted config missing sync_all_offline: err=%v raw=%s", err, rawCfg)
	}
	res, err = engB.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("sync all offline: %v", err)
	}
	if res.AssetsDeferred != 0 || !vB.HasLocalAsset(ctx, rec.SHA256) {
		t.Fatalf("sync all offline result = %+v local=%v", res, vB.HasLocalAsset(ctx, rec.SHA256))
	}
	_ = node

	// Config persists across engine recreation.
	engB2, err := websync.NewEngine(websync.Options{Vault: vB, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine reload: %v", err)
	}
	defer func() { _ = engB2.Close() }()
	if !engB2.SyncAllOffline() || engB2.LazyAssetThreshold() != 1024 {
		t.Fatalf("reloaded settings offline=%v threshold=%d", engB2.SyncAllOffline(), engB2.LazyAssetThreshold())
	}

	// Cancellation aborts an in-flight on-demand download and leaves no partial asset.
	bigData := bytes.Repeat([]byte("B"), (6<<20)+7)
	bigRec, err := f.vault.StoreBlobAsset(ctx, "cancel.pdf", "application/pdf", bigData)
	if err != nil {
		t.Fatalf("StoreBlobAsset(big): %v", err)
	}
	if _, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Cancel PDF",
		Blob: &vault.NodeBlob{AssetID: bigRec.SHA256, Filename: "cancel.pdf", MimeType: "application/pdf", ByteSize: bigRec.ByteSize},
	}); err != nil {
		t.Fatalf("CreateNode(big): %v", err)
	}
	if res := f.sync(t, websync.TriggerManual); res.AssetsUploaded != 1 {
		t.Fatalf("upload big result = %+v", res)
	}
	// Peer uses default threshold now (fresh engine) -> large asset deferred.
	vC, engC := openPeerEngine(t, f.vault, f.server.URL())
	if res, err := engC.Sync(ctx, websync.TriggerManual); err != nil || res.AssetsDeferred != 1 {
		t.Fatalf("peer big sync = %+v err=%v", res, err)
	}
	if vC.HasLocalAsset(ctx, bigRec.SHA256) {
		t.Fatalf("big asset unexpectedly fetched during sync")
	}
	f.server.AssetGETDelay = 250 * time.Millisecond
	beforeGets := f.server.Counters()["get"]
	cancelCtx, cancel := context.WithCancel(ctx)
	errCh := make(chan error, 1)
	go func() {
		_, ferr := engC.FetchAsset(cancelCtx, bigRec.SHA256, nil)
		errCh <- ferr
	}()
	deadline := time.Now().Add(3 * time.Second)
	for f.server.Counters()["get"] <= beforeGets && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.server.Counters()["get"] <= beforeGets {
		cancel()
		t.Fatalf("fetch GET never started")
	}
	cancel()
	select {
	case ferr := <-errCh:
		if ferr == nil || !errors.Is(ferr, context.Canceled) {
			t.Fatalf("cancelled FetchAsset err = %v, want context.Canceled", ferr)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("FetchAsset did not return after cancel")
	}
	if vC.HasLocalAsset(ctx, bigRec.SHA256) {
		t.Fatalf("cancelled fetch stored partial asset")
	}
	entries, _ := os.ReadDir(filepath.Join(vC.RuntimeDir(), "tmp"))
	for _, e := range entries {
		if !e.IsDir() {
			t.Fatalf("cancelled fetch left temp file %s", e.Name())
		}
	}
}

func TestCorruptRemoteAssetIsRejectedBySha256Verification(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	data := []byte("expected asset payload for digest verification")
	rec, err := f.vault.StoreBlobAsset(ctx, "verify.pdf", "application/pdf", data)
	if err != nil {
		t.Fatalf("StoreBlobAsset: %v", err)
	}
	if _, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Verify",
		Blob: &vault.NodeBlob{AssetID: rec.SHA256, Filename: "verify.pdf", MimeType: "application/pdf", ByteSize: rec.ByteSize},
	}); err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if res := f.sync(t, websync.TriggerManual); res.AssetsUploaded != 1 {
		t.Fatalf("upload result = %+v", res)
	}
	// Corrupt the remote asset while keeping the expected content-addressed path.
	f.server.SetFile(assetRelPath(rec.SHA256, "pdf"), []byte("corrupted bytes"))

	vB, engB := openPeerEngine(t, f.vault, f.server.URL())
	res, err := engB.Sync(ctx, websync.TriggerManual)
	if err == nil || !errors.Is(err, vault.ErrAssetChecksumMismatch) {
		t.Fatalf("peer sync corrupt asset err = %v result=%+v, want ErrAssetChecksumMismatch", err, res)
	}
	if vB.HasLocalAsset(ctx, rec.SHA256) {
		t.Fatalf("corrupt remote asset was stored locally")
	}
	if _, err := engB.FetchAsset(ctx, rec.SHA256, nil); !errors.Is(err, vault.ErrAssetChecksumMismatch) {
		t.Fatalf("FetchAsset corrupt err = %v, want ErrAssetChecksumMismatch", err)
	}
	if vB.HasLocalAsset(ctx, rec.SHA256) {
		t.Fatalf("corrupt FetchAsset stored local asset")
	}
}

func TestStreamingAssetTransferWithConfiguredVaultCipherFallback(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	cipher := reverseBlobCipher{}
	rootA := filepath.Join(t.TempDir(), "vault-cipher-a")
	vA, err := vault.CreateVault(ctx, rootA, vault.WithCipher(cipher))
	if err != nil {
		t.Fatalf("CreateVault A: %v", err)
	}
	t.Cleanup(func() { _ = vA.Close() })
	engA, err := websync.NewEngine(websync.Options{Vault: vA, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine A: %v", err)
	}
	t.Cleanup(func() { _ = engA.Close() })
	if _, err := engA.Configure(ctx, websync.WebDAVSettings{RemoteURL: srv.URL()}); err != nil {
		t.Fatalf("Configure A: %v", err)
	}
	if _, err := engA.BindRemote(ctx, false); err != nil {
		t.Fatalf("BindRemote A: %v", err)
	}
	data := []byte("cipher-stream-asset-payload")
	rec, err := vA.StoreBlobAsset(ctx, "secret.pdf", "application/pdf", data)
	if err != nil {
		t.Fatalf("StoreBlobAsset: %v", err)
	}
	node, err := vA.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Secret",
		Blob: &vault.NodeBlob{AssetID: rec.SHA256, Filename: "secret.pdf", MimeType: "application/pdf", ByteSize: rec.ByteSize},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if _, err := engA.Sync(ctx, websync.TriggerManual); err != nil {
		t.Fatalf("Sync A: %v", err)
	}
	rawRemote, ok := srv.Data(assetRelPath(rec.SHA256, "pdf"))
	if !ok || bytes.Equal(rawRemote, data) {
		t.Fatalf("remote encrypted asset missing or plaintext: exists=%v", ok)
	}
	vB, engB := openPeerEngineWithCipher(t, vA, srv.URL(), cipher)
	res, err := engB.Sync(ctx, websync.TriggerManual)
	if err != nil || res.Pulled != 1 || res.AssetsDeferred != 0 {
		t.Fatalf("peer cipher sync = %+v err=%v", res, err)
	}
	if _, got, err := vB.ReadAssetBytes(ctx, rec.SHA256); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("peer decrypted asset mismatch err=%v", err)
	}
	if _, err := vB.GetNode(ctx, node.ID); err != nil {
		t.Fatalf("peer node missing: %v", err)
	}
}

func openPeerEngineWithCipher(t *testing.T, sourceVault *vault.Vault, srvURL string, cipher vault.BlobCipher) (*vault.Vault, *websync.Engine) {
	t.Helper()
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "peer-vault-cipher")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir peer: %v", err)
	}
	localMetaRaw, err := os.ReadFile(filepath.Join(sourceVault.Root(), vault.VaultMetaFilename))
	if err != nil {
		t.Fatalf("read source vault.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, vault.VaultMetaFilename), localMetaRaw, 0o644); err != nil {
		t.Fatalf("write peer vault.json: %v", err)
	}
	v, err := vault.OpenVault(ctx, root, vault.WithCipher(cipher))
	if err != nil {
		t.Fatalf("OpenVault peer: %v", err)
	}
	eng, err := websync.NewEngine(websync.Options{Vault: v, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine peer: %v", err)
	}
	t.Cleanup(func() {
		_ = eng.Close()
		_ = v.Close()
	})
	if _, err := eng.Configure(ctx, websync.WebDAVSettings{RemoteURL: srvURL}); err != nil {
		t.Fatalf("Configure peer: %v", err)
	}
	return v, eng
}
