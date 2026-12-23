package websync_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
	"github.com/jacktea/gota/internal/websync/webtest"
)

func TestRemoteTopologyUsesOnlyVaultNodesAndObjects(t *testing.T) {
	ctx := context.Background()
	srv := webtest.New()
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var requestedPaths []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestedPaths = append(requestedPaths, r.URL.Path)
		mu.Unlock()
		req, err := http.NewRequestWithContext(r.Context(), r.Method, srv.HTTP.URL+r.URL.RequestURI(), r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		req.Header = r.Header.Clone()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		buf := make([]byte, 32*1024)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				_, _ = w.Write(buf[:n])
			}
			if rerr != nil {
				break
			}
		}
	}))
	t.Cleanup(proxy.Close)

	root := filepath.Join(t.TempDir(), "vault")
	v, err := vault.CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })
	eng, err := websync.NewEngine(websync.Options{Vault: v, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.Configure(ctx, websync.WebDAVSettings{RemoteURL: proxy.URL + "/dav"}); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if _, err := eng.BindRemote(ctx, false); err != nil {
		t.Fatalf("BindRemote: %v", err)
	}
	doc, err := createDocNode(v, "Topology Doc", testKDoc("hello v3"))
	if err != nil {
		t.Fatalf("CreateKDocNode: %v", err)
	}
	res, err := eng.Sync(ctx, websync.TriggerManual)
	if err != nil || res.Pushed != 1 {
		t.Fatalf("Sync: res=%+v err=%v", res, err)
	}
	if !srv.HasDir("nodes") || !srv.HasDir("objects") {
		t.Fatalf("expected nodes/ and objects/ collections on remote")
	}
	if srv.HasDir("docs") || srv.HasDir("assets") {
		t.Fatalf("legacy docs/ or assets/ collection was created on remote")
	}
	if !srv.Exists("nodes/" + doc.ID + ".json") {
		t.Fatalf("expected nodes/%s.json on remote", doc.ID)
	}
	if srv.Exists("docs/" + doc.ID + ".kdoc.json") {
		t.Fatalf("unexpected legacy .kdoc.json on remote")
	}
	mu.Lock()
	paths := append([]string(nil), requestedPaths...)
	mu.Unlock()
	for _, p := range paths {
		if strings.Contains(p, "/docs") || strings.Contains(p, "/assets") || strings.Contains(p, ".kdoc.json") {
			t.Fatalf("sync probed or wrote legacy path %q", p)
		}
	}

	// Pre-existing docs/ or assets/ on an unbound remote is rejected as foreign.
	legacySrv := webtest.New()
	t.Cleanup(legacySrv.Close)
	legacySrv.SetFile("docs/legacy.kdoc.json", []byte(`{}`))
	root2 := filepath.Join(t.TempDir(), "vault2")
	v2, err := vault.CreateVault(ctx, root2)
	if err != nil {
		t.Fatalf("CreateVault 2: %v", err)
	}
	t.Cleanup(func() { _ = v2.Close() })
	eng2, err := websync.NewEngine(websync.Options{Vault: v2, SecretStore: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatalf("NewEngine 2: %v", err)
	}
	t.Cleanup(func() { _ = eng2.Close() })
	if _, err := eng2.Configure(ctx, websync.WebDAVSettings{RemoteURL: legacySrv.URL()}); err != nil {
		t.Fatalf("Configure 2: %v", err)
	}
	if _, err := eng2.BindRemote(ctx, false); !errors.Is(err, websync.ErrForeignRemote) {
		t.Fatalf("BindRemote on legacy docs/ = %v, want ErrForeignRemote", err)
	}
}

func TestEagerFetchKDocAndMarkdownPayloadsBeyondLazyThreshold(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)

	largeText := strings.Repeat("important-inline-content-", 120) // > 3 KiB
	kdocNode, err := f.vault.CreateKDocNode(ctx, vault.CreateKDocNodeInput{
		Title: "Large KDoc",
		Kdoc:  testKDoc(largeText),
	})
	if err != nil {
		t.Fatalf("CreateKDocNode: %v", err)
	}
	imgData := pngBytes(t, 12, 34, 56)
	imgRec, err := f.vault.StoreObject(ctx, "inline.png", "image/png", imgData)
	if err != nil {
		t.Fatalf("StoreObject: %v", err)
	}
	mdBody := []byte("# Large Markdown\n\n" + largeText + "\n\n![img](kdoc://asset/" + imgRec.SHA256 + ")\n")
	mdRec, err := f.vault.StoreBlobObject(ctx, "large.md", "text/markdown", mdBody)
	if err != nil {
		t.Fatalf("StoreBlobObject(md): %v", err)
	}
	if _, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeMarkdown, Title: "Large MD",
		Payload: &vault.ObjectRef{ObjectID: mdRec.SHA256, Filename: "large.md", MimeType: "text/markdown", ByteSize: mdRec.ByteSize},
	}); err != nil {
		t.Fatalf("CreateNode(md): %v", err)
	}
	pdfData := bytes.Repeat([]byte("P"), 4096)
	pdfRec, err := f.vault.StoreBlobObject(ctx, "large.pdf", "application/pdf", pdfData)
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	if _, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Large PDF",
		Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "large.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
	}); err != nil {
		t.Fatalf("CreateNode(pdf): %v", err)
	}

	if res := f.sync(t, websync.TriggerManual); res.Pushed != 3 {
		t.Fatalf("push sync = %+v, want 3", res)
	}

	// Set a tiny threshold (512 bytes) on peer: kdoc & markdown payloads MUST
	// still be eagerly fetched, while the large PDF payload MUST be deferred.
	vB, engB := openPeerEngine(t, f.vault, f.server.URL(), func(o *websync.Options) {
		o.LazyObjectThresholdBytes = 512
	})
	resB, err := engB.Sync(ctx, websync.TriggerManual)
	if err != nil {
		t.Fatalf("peer sync: %v", err)
	}
	if resB.Pulled != 3 || resB.ObjectsDeferred != 1 {
		t.Fatalf("peer sync = %+v, want 3 pulled and only 1 deferred (PDF)", resB)
	}
	if !vB.HasLocalObject(ctx, kdocNode.Payload.ObjectID) {
		t.Fatalf("kdoc payload above threshold was wrongly deferred")
	}
	if !vB.HasLocalObject(ctx, mdRec.SHA256) {
		t.Fatalf("markdown payload above threshold was wrongly deferred")
	}
	if vB.HasLocalObject(ctx, pdfRec.SHA256) {
		t.Fatalf("large PDF payload was eagerly fetched despite threshold")
	}
}

func TestPDFAnnotationsSidecarOnlySyncAndConflictMergeDispatch(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)

	pdfData := []byte("%PDF-1.7\ncontent\n")
	pdfRec, err := f.vault.StoreBlobObject(ctx, "paper.pdf", "application/pdf", pdfData)
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	annV1, err := f.vault.StoreBlobObject(ctx, "paper.annotations.json", "application/json", []byte(`{"annotations":[{"id":"a1"}]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(annV1): %v", err)
	}
	fileNode, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind: vault.NodeKindDocument, DocType: vault.DocTypeFile, Title: "Annotated Paper",
		Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: annV1.SHA256, MimeType: "application/json", ByteSize: annV1.ByteSize},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(pdf): %v", err)
	}
	baseHash := fileNode.ContentHash
	if res := f.sync(t, websync.TriggerManual); res.Pushed != 1 {
		t.Fatalf("initial push = %+v", res)
	}

	// Single-sided change to sidecars["annotations"] keeps content_hash identical
	// yet MUST still upload/download via whole-envelope file_sha256.
	annV2, err := f.vault.StoreBlobObject(ctx, "paper.annotations.json", "application/json", []byte(`{"annotations":[{"id":"a1"},{"id":"a2"}]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(annV2): %v", err)
	}
	updated, err := f.vault.UpdateObjectDocument(ctx, fileNode.ID, vault.ObjectDocumentUpdate{
		SetSidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: annV2.SHA256, MimeType: "application/json", ByteSize: annV2.ByteSize},
		},
	})
	if err != nil {
		t.Fatalf("UpdateObjectDocument: %v", err)
	}
	if updated.ContentHash != baseHash {
		t.Fatalf("content_hash changed on annotations-only update: %q -> %q", baseHash, updated.ContentHash)
	}
	res := f.sync(t, websync.TriggerManual)
	if res.Pushed != 1 || res.ObjectsUploaded != 1 {
		t.Fatalf("annotations-only push = %+v, want 1 push and 1 object upload", res)
	}
	vB, engB := openPeerEngine(t, f.vault, f.server.URL())
	resB, err := engB.Sync(ctx, websync.TriggerManual)
	if err != nil || resB.Pulled != 1 {
		t.Fatalf("peer pull = %+v err=%v", resB, err)
	}
	peerNode, err := vB.GetNode(ctx, fileNode.ID)
	if err != nil {
		t.Fatalf("peer GetNode: %v", err)
	}
	if peerNode.SidecarObjectID(vault.SidecarAnnotations) != annV2.SHA256 {
		t.Fatalf("peer annotations sidecar = %q, want %q", peerNode.SidecarObjectID(vault.SidecarAnnotations), annV2.SHA256)
	}

	// Dual-sided annotations-only modification dispatches to pdf_annotations conflict tier.
	annLocal, err := f.vault.StoreBlobObject(ctx, "paper.annotations.json", "application/json", []byte(`{"annotations":[{"id":"local"}]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(annLocal): %v", err)
	}
	if _, err := f.vault.UpdateObjectDocument(ctx, fileNode.ID, vault.ObjectDocumentUpdate{
		SetSidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: annLocal.SHA256, MimeType: "application/json", ByteSize: annLocal.ByteSize},
		},
	}); err != nil {
		t.Fatalf("local annotations update: %v", err)
	}
	annRemote, err := vB.StoreBlobObject(ctx, "paper.annotations.json", "application/json", []byte(`{"annotations":[{"id":"remote"}]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(annRemote): %v", err)
	}
	if _, err := vB.UpdateObjectDocument(ctx, fileNode.ID, vault.ObjectDocumentUpdate{
		SetSidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: annRemote.SHA256, MimeType: "application/json", ByteSize: annRemote.ByteSize},
		},
	}); err != nil {
		t.Fatalf("remote annotations update: %v", err)
	}
	if _, err := engB.Sync(ctx, websync.TriggerManual); err != nil {
		t.Fatalf("peer annotations push: %v", err)
	}
	res = f.sync(t, websync.TriggerManual)
	if res.Conflicts != 1 {
		t.Fatalf("dual annotations sync = %+v, want 1 conflict", res)
	}
	conflicts, err := f.engine.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ListConflicts = %+v err=%v", conflicts, err)
	}
	c := conflicts[0]
	if c.Kind != websync.ConflictContent || c.Tier != websync.ConflictTierPDFAnnotations || !c.AnnotationsOnly || c.PayloadConflict {
		t.Fatalf("PDF annotations conflict = %+v", c)
	}
	if c.LocalAnnotationsObjectID != annLocal.SHA256 || c.RemoteAnnotationsObjectID != annRemote.SHA256 {
		t.Fatalf("annotation object IDs mismatch: %+v", c)
	}
	if !strings.HasSuffix(c.RemoteFile, ".json") || strings.Contains(c.RemoteFile, ".kdoc.json") {
		t.Fatalf("staged conflict filename = %q, want *.json", c.RemoteFile)
	}

	// GC must conservatively retain objects referenced inside .vault/conflicts/*.json.
	scan, err := f.vault.ScanObjectReferences(ctx)
	if err != nil {
		t.Fatalf("ScanObjectReferences: %v", err)
	}
	if !scan.Referenced[annRemote.SHA256] {
		t.Fatalf("GC scan missed remote annotation object %s in %s", annRemote.SHA256, c.StagedPath)
	}
}

func TestUnknownDocTypeSyncsLosslesslyAndFallsBackToGenericConflict(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)

	payloadData := []byte(`{"nodes":[{"id":"root","label":"Root"}]}`)
	payloadRec, err := f.vault.StoreBlobObject(ctx, "map.mindmap.json", "application/vnd.example.mindmap+json", payloadData)
	if err != nil {
		t.Fatalf("StoreBlobObject(payload): %v", err)
	}
	thumbData := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>`)
	thumbRec, err := f.vault.StoreBlobObject(ctx, "thumb.svg", "image/svg+xml", thumbData)
	if err != nil {
		t.Fatalf("StoreBlobObject(thumb): %v", err)
	}
	created, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocType("mindmap.v1"),
		Title:   "My Mindmap",
		Payload: &vault.ObjectRef{
			ObjectID:      payloadRec.SHA256,
			Filename:      "map.mindmap.json",
			MimeType:      "application/vnd.example.mindmap+json",
			ByteSize:      payloadRec.ByteSize,
			SchemaVersion: 2,
			Meta:          map[string]any{"engine": "xmind"},
		},
		Sidecars: map[string]vault.ObjectRef{
			"custom/thumbnail": {
				ObjectID: thumbRec.SHA256,
				MimeType: "image/svg+xml",
				ByteSize: thumbRec.ByteSize,
				Meta:     map[string]any{"theme": "light"},
			},
		},
		Meta: map[string]any{"layout": "radial", "zoom": float64(1.25)},
	})
	if err != nil {
		t.Fatalf("CreateNode(unknown): %v", err)
	}
	if res := f.sync(t, websync.TriggerManual); res.Pushed != 1 || res.ObjectsUploaded != 2 {
		t.Fatalf("push unknown = %+v", res)
	}

	vB, engB := openPeerEngine(t, f.vault, f.server.URL())
	resB, err := engB.Sync(ctx, websync.TriggerManual)
	if err != nil || resB.Pulled != 1 {
		t.Fatalf("pull unknown = %+v err=%v", resB, err)
	}
	got, err := vB.GetNode(ctx, created.ID)
	if err != nil {
		t.Fatalf("peer GetNode(unknown): %v", err)
	}
	if got.DocType != vault.DocType("mindmap.v1") || got.Payload == nil || got.Payload.SchemaVersion != 2 {
		t.Fatalf("unknown node payload lost: %+v", got)
	}
	if !reflect.DeepEqual(got.Meta, created.Meta) {
		t.Fatalf("unknown node meta = %#v, want %#v", got.Meta, created.Meta)
	}
	if !reflect.DeepEqual(got.Sidecars, created.Sidecars) {
		t.Fatalf("unknown node sidecars = %#v, want %#v", got.Sidecars, created.Sidecars)
	}
	if _, raw, err := vB.ReadObjectBytes(ctx, payloadRec.SHA256); err != nil || !bytes.Equal(raw, payloadData) {
		t.Fatalf("unknown payload bytes mismatch err=%v", err)
	}
	if _, raw, err := vB.ReadObjectBytes(ctx, thumbRec.SHA256); err != nil || !bytes.Equal(raw, thumbData) {
		t.Fatalf("unknown sidecar bytes mismatch err=%v", err)
	}

	// Verify dual-sided update classifies as generic choose-one/fork-copy conflict.
	localPayload, _ := vB.StoreBlobObject(ctx, "map.mindmap.json", "application/vnd.example.mindmap+json", []byte(`{"nodes":[{"id":"local"}]}`))
	remotePayload, _ := f.vault.StoreBlobObject(ctx, "map.mindmap.json", "application/vnd.example.mindmap+json", []byte(`{"nodes":[{"id":"remote"}]}`))
	if _, err := vB.UpdateObjectDocument(ctx, created.ID, vault.ObjectDocumentUpdate{
		Payload: &vault.ObjectRef{ObjectID: localPayload.SHA256, Filename: "map.mindmap.json", MimeType: "application/vnd.example.mindmap+json", ByteSize: localPayload.ByteSize, SchemaVersion: 2},
	}); err != nil {
		t.Fatalf("peer update: %v", err)
	}
	if _, err := f.vault.UpdateObjectDocument(ctx, created.ID, vault.ObjectDocumentUpdate{
		Payload: &vault.ObjectRef{ObjectID: remotePayload.SHA256, Filename: "map.mindmap.json", MimeType: "application/vnd.example.mindmap+json", ByteSize: remotePayload.ByteSize, SchemaVersion: 2},
	}); err != nil {
		t.Fatalf("local update: %v", err)
	}
	f.sync(t, websync.TriggerManual)
	resB, err = engB.Sync(ctx, websync.TriggerManual)
	if err != nil || resB.Conflicts != 1 {
		t.Fatalf("peer conflict sync = %+v err=%v", resB, err)
	}
	conflicts, _ := engB.ListConflicts(ctx)
	if len(conflicts) != 1 || conflicts[0].Tier != websync.ConflictTierFileMetadata || conflicts[0].DocType != "mindmap.v1" || !conflicts[0].PayloadConflict {
		t.Fatalf("unknown doc_type conflict = %+v", conflicts)
	}
}

func TestRemoteDeleteUsesNodesDirAndObjectsListing(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	doc := f.createDoc(t, "Cleanup", "to be purged")
	f.sync(t, websync.TriggerManual)

	objects, err := f.engine.ListRemoteObjects(ctx)
	if err != nil || len(objects) != 1 {
		t.Fatalf("ListRemoteObjects = %+v err=%v, want 1", objects, err)
	}
	if !strings.HasPrefix(objects[0].Path, "objects/") {
		t.Fatalf("remote object path = %q, want objects/ prefix", objects[0].Path)
	}
	if err := f.engine.DeleteRemoteDocs(ctx, []string{doc.ID}); err != nil {
		t.Fatalf("DeleteRemoteDocs: %v", err)
	}
	if f.server.Exists("nodes/" + doc.ID + ".json") {
		t.Fatalf("DeleteRemoteDocs did not delete nodes/%s.json", doc.ID)
	}
	if err := f.engine.DeleteRemoteObjectPaths(ctx, []string{objects[0].Path}); err != nil {
		t.Fatalf("DeleteRemoteObjectPaths: %v", err)
	}
	if f.server.Exists(objects[0].Path) {
		t.Fatalf("DeleteRemoteObjectPaths did not delete %s", objects[0].Path)
	}
}

func TestStageConflictFetchesMissingInlineObjectWhenPayloadAlreadyLocal(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)

	doc, err := f.vault.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeMarkdown,
		Title:   "Conflict MD",
		Payload: func() *vault.ObjectRef {
			rec, serr := f.vault.StoreBlobObject(ctx, "note.md", "text/markdown", []byte("# base\n"))
			if serr != nil {
				t.Fatalf("StoreBlobObject base: %v", serr)
			}
			return &vault.ObjectRef{ObjectID: rec.SHA256, Filename: "note.md", MimeType: "text/markdown", ByteSize: rec.ByteSize}
		}(),
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if res := f.sync(t, websync.TriggerManual); res.Pushed != 1 {
		t.Fatalf("initial push = %+v", res)
	}

	vB, engB := openPeerEngine(t, f.vault, f.server.URL())
	if resB, err := engB.Sync(ctx, websync.TriggerManual); err != nil || resB.Pulled != 1 {
		t.Fatalf("peer pull = %+v err=%v", resB, err)
	}

	// Peer adds an image referenced inline by the updated markdown payload.
	imgData := pngBytes(t, 200, 100, 50)
	imgRec, err := vB.StoreObject(ctx, "conflict-inline.png", "image/png", imgData)
	if err != nil {
		t.Fatalf("peer StoreObject: %v", err)
	}
	remoteMD := []byte("# remote\n\n![pic](kdoc://asset/" + imgRec.SHA256 + ")\n")
	remoteMDRec, err := vB.StoreBlobObject(ctx, "note.md", "text/markdown", remoteMD)
	if err != nil {
		t.Fatalf("peer StoreBlobObject(md): %v", err)
	}
	if _, err := vB.UpdateObjectDocument(ctx, doc.ID, vault.ObjectDocumentUpdate{
		Payload: &vault.ObjectRef{ObjectID: remoteMDRec.SHA256, Filename: "note.md", MimeType: "text/markdown", ByteSize: remoteMDRec.ByteSize},
	}); err != nil {
		t.Fatalf("peer UpdateObjectDocument: %v", err)
	}
	if _, err := engB.Sync(ctx, websync.TriggerManual); err != nil {
		t.Fatalf("peer push: %v", err)
	}

	// Local diverges, AND pre-caches ONLY the remote markdown payload object
	// locally while leaving the inline-referenced image missing.
	localMDRec, err := f.vault.StoreBlobObject(ctx, "note.md", "text/markdown", []byte("# local\n"))
	if err != nil {
		t.Fatalf("local StoreBlobObject(md): %v", err)
	}
	if _, err := f.vault.UpdateObjectDocument(ctx, doc.ID, vault.ObjectDocumentUpdate{
		Payload: &vault.ObjectRef{ObjectID: localMDRec.SHA256, Filename: "note.md", MimeType: "text/markdown", ByteSize: localMDRec.ByteSize},
	}); err != nil {
		t.Fatalf("local UpdateObjectDocument: %v", err)
	}
	if _, err := f.vault.StoreBlobObject(ctx, "note.md", "text/markdown", remoteMD); err != nil {
		t.Fatalf("pre-cache remote md payload: %v", err)
	}
	if !f.vault.HasLocalObject(ctx, remoteMDRec.SHA256) || f.vault.HasLocalObject(ctx, imgRec.SHA256) {
		t.Fatalf("precondition failed: payload local=%v, img local=%v",
			f.vault.HasLocalObject(ctx, remoteMDRec.SHA256), f.vault.HasLocalObject(ctx, imgRec.SHA256))
	}

	res := f.sync(t, websync.TriggerManual)
	if res.Conflicts != 1 {
		t.Fatalf("sync = %+v, want 1 conflict", res)
	}
	if !f.vault.HasLocalObject(ctx, imgRec.SHA256) {
		t.Fatalf("stage() did not fetch missing inline object %s when remote payload was already local", imgRec.SHA256)
	}
}
