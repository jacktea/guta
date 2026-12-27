package app_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
)

func TestAppPDFAnnotationsMergeByIDAndUpdatedAtIncludingComments(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	v := a.ActiveVault()

	pdfRec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4\nimmutable body\n"))
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	baseAnn, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{"version":"1.0","annotations":[]}`))
	if err != nil {
		t.Fatalf("StoreBlobObject(base ann): %v", err)
	}
	pdfNode, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Paper",
		Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: baseAnn.SHA256, Filename: "annotations.json", MimeType: baseAnn.MediaType, ByteSize: baseAnn.ByteSize},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	localData := []byte(`{
		"version":"1.0",
		"annotations":[
			{
				"id":"a1","pageIndex":0,"type":"highlight",
				"metadata":{"createdAt":100,"updatedAt":300,"content":"local newer"},
				"commentThread":{
					"id":"a1","targetAnnotationId":"a1",
					"comments":[
						{"id":"c1","authorId":"u1","content":{"text":"local old"},"createdAt":10,"updatedAt":50},
						{"id":"c2","authorId":"u1","content":{"text":"local only"},"createdAt":20,"updatedAt":60}
					]
				}
			}
		]
	}`)
	localAnn, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", localData)
	if err != nil {
		t.Fatalf("StoreBlobObject(local): %v", err)
	}
	updateLocalNode(t, v, pdfNode.ID, func(in *vault.ResolvedNodeInput) {
		in.Sidecars = map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: localAnn.SHA256, Filename: "annotations.json", MimeType: localAnn.MediaType, ByteSize: localAnn.ByteSize},
		}
	})
	remoteData := []byte(`{
		"version":"1.0",
		"annotations":[
			{
				"id":"a1","pageIndex":0,"type":"highlight",
				"metadata":{"createdAt":100,"updatedAt":200,"content":"remote older"},
				"commentThread":{
					"id":"a1","targetAnnotationId":"a1",
					"comments":[
						{"id":"c1","authorId":"u1","content":{"text":"remote newer"},"createdAt":10,"updatedAt":70},
						{"id":"c3","authorId":"u2","content":{"text":"remote only"},"createdAt":30,"updatedAt":40}
					]
				}
			},
			{"id":"a2","pageIndex":1,"type":"underline","metadata":{"createdAt":50,"updatedAt":60,"content":"remote annotation only"}}
		]
	}`)
	remoteAnnSHA, remoteAnnSize := storeRemoteBlobOnServer(t, srv, "annotations.json", "application/json", remoteData)
	remote := fetchRemoteAppNode(t, srv, pdfNode.ID)
	remote.SetSidecar(vault.SidecarAnnotations, vault.ObjectRef{ObjectID: remoteAnnSHA, Filename: "annotations.json", MimeType: "application/json", ByteSize: remoteAnnSize})
	remote.Rev++
	putRemoteAppNodeAny(t, srv, remote)
	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict sync = %+v err=%v", res, err)
	}
	conflicts, err := a.ListConflicts(ctx)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("conflicts = %+v err=%v", conflicts, err)
	}
	detail, err := a.GetConflictDetail(ctx, conflicts[0].ID)
	if err != nil {
		t.Fatalf("GetConflictDetail: %v", err)
	}
	if detail.File == nil || detail.File.AnnotationsMerge == nil || !detail.File.AnnotationsOnly {
		t.Fatalf("detail file merge = %+v file=%+v", detail, detail.File)
	}
	if detail.File.AnnotationsMerge.LocalCount != 1 || detail.File.AnnotationsMerge.RemoteCount != 2 ||
		detail.File.AnnotationsMerge.MergedCount != 2 || len(detail.File.AnnotationsMerge.Conflicts) != 0 {
		t.Fatalf("annotations merge detail = %+v", detail.File.AnnotationsMerge)
	}

	resolved, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: conflicts[0].ID,
		Metadata:   detail.DefaultChoice,
		Action:     app.ConflictActionMerge,
	})
	if err != nil {
		t.Fatalf("ResolveConflict merge: %v", err)
	}
	if resolved.Payload == nil || resolved.Payload.ObjectID != pdfRec.SHA256 {
		t.Fatalf("merge rewrote original PDF payload: %+v", resolved.Payload)
	}
	mergedAnnID := resolved.SidecarObjectID(vault.SidecarAnnotations)
	if mergedAnnID == "" || mergedAnnID == localAnn.SHA256 || mergedAnnID == remoteAnnSHA {
		t.Fatalf("merged annotations sidecar not stored: %q", mergedAnnID)
	}
	_, mergedRaw, err := v.ReadObjectBytes(ctx, mergedAnnID)
	if err != nil {
		t.Fatalf("ReadObjectBytes merged: %v", err)
	}
	var merged struct {
		Version     string `json:"version"`
		Annotations []struct {
			ID       string `json:"id"`
			Metadata struct {
				Content string `json:"content"`
			} `json:"metadata"`
			CommentThread struct {
				Comments []struct {
					ID      string `json:"id"`
					Content struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"comments"`
			} `json:"commentThread"`
		} `json:"annotations"`
	}
	if err := json.Unmarshal(mergedRaw, &merged); err != nil {
		t.Fatalf("decode merged: %v raw=%s", err, mergedRaw)
	}
	if len(merged.Annotations) != 2 {
		t.Fatalf("merged annotations = %+v raw=%s", merged.Annotations, mergedRaw)
	}
	byID := map[string]string{}
	comments := map[string]string{}
	for _, ann := range merged.Annotations {
		byID[ann.ID] = ann.Metadata.Content
		for _, c := range ann.CommentThread.Comments {
			comments[c.ID] = c.Content.Text
		}
	}
	if byID["a1"] != "local newer" || byID["a2"] != "remote annotation only" {
		t.Fatalf("merged annotation contents = %+v", byID)
	}
	if comments["c1"] != "remote newer" || comments["c2"] != "local only" || comments["c3"] != "remote only" {
		t.Fatalf("merged comments = %+v", comments)
	}
	if res, err := a.SyncNow(ctx); err != nil || res.Pushed != 1 || res.Conflicts != 0 {
		t.Fatalf("post-merge sync = %+v err=%v", res, err)
	}
	_, pdfAfter, err := v.ReadObjectBytes(ctx, pdfRec.SHA256)
	if err != nil || string(pdfAfter) != "%PDF-1.4\nimmutable body\n" {
		t.Fatalf("original PDF modified: %q err=%v", string(pdfAfter), err)
	}
}

func TestAppPDFAnnotationTieBreaksWithPerItemChoices(t *testing.T) {
	ctx := context.Background()
	clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	a, srv, _, _ := newAppWithServer(t, clock)
	v := a.ActiveVault()
	pdfRec, _ := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4\n"))
	baseAnn, _ := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{"version":"1.0","annotations":[]}`))
	node, err := a.CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Tie Paper",
		Payload: &vault.ObjectRef{ObjectID: pdfRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize},
		Sidecars: map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: baseAnn.SHA256, Filename: "annotations.json", MimeType: baseAnn.MediaType, ByteSize: baseAnn.ByteSize},
		},
	})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if _, err := a.SyncNow(ctx); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	localData := []byte(`{"version":"1.0","annotations":[{"id":"tie","pageIndex":0,"type":"text","metadata":{"createdAt":100,"updatedAt":200,"content":"local"},"commentThread":{"id":"tie","targetAnnotationId":"tie","comments":[{"id":"c1","authorId":"u1","content":{"text":"local comment"},"createdAt":10,"updatedAt":20}]}}]}`)
	localAnn, _ := v.StoreBlobObject(ctx, "annotations.json", "application/json", localData)
	updateLocalNode(t, v, node.ID, func(in *vault.ResolvedNodeInput) {
		in.Sidecars = map[string]vault.ObjectRef{
			vault.SidecarAnnotations: {ObjectID: localAnn.SHA256, Filename: "annotations.json", MimeType: localAnn.MediaType, ByteSize: localAnn.ByteSize},
		}
	})
	remoteData := []byte(`{"version":"1.0","annotations":[{"id":"tie","pageIndex":0,"type":"text","metadata":{"createdAt":100,"updatedAt":200,"content":"remote"},"commentThread":{"id":"tie","targetAnnotationId":"tie","comments":[{"id":"c1","authorId":"u1","content":{"text":"remote comment"},"createdAt":10,"updatedAt":20}]}}]}`)
	remoteSHA, remoteSize := storeRemoteBlobOnServer(t, srv, "annotations.json", "application/json", remoteData)
	remote := fetchRemoteAppNode(t, srv, node.ID)
	remote.SetSidecar(vault.SidecarAnnotations, vault.ObjectRef{ObjectID: remoteSHA, Filename: "annotations.json", MimeType: "application/json", ByteSize: remoteSize})
	remote.Rev++
	putRemoteAppNodeAny(t, srv, remote)
	if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
		t.Fatalf("conflict sync = %+v err=%v", res, err)
	}
	conflicts, _ := a.ListConflicts(ctx)
	detail, err := a.GetConflictDetail(ctx, conflicts[0].ID)
	if err != nil {
		t.Fatalf("GetConflictDetail: %v", err)
	}
	if detail.File == nil || detail.File.AnnotationsMerge == nil || len(detail.File.AnnotationsMerge.Conflicts) != 2 {
		t.Fatalf("expected annotation+comment conflicts, got %+v", detail.File)
	}
	resolved, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
		ConflictID: conflicts[0].ID,
		Metadata:   detail.DefaultChoice,
		Action:     app.ConflictActionMerge,
		AnnotationChoices: map[string]app.ConflictFieldChoice{
			"annotation:tie": app.ChoiceRemote,
			"comment:c1":     app.ChoiceLocal,
		},
	})
	if err != nil {
		t.Fatalf("ResolveConflict choices: %v", err)
	}
	_, raw, _ := v.ReadObjectBytes(ctx, resolved.SidecarObjectID(vault.SidecarAnnotations))
	if !strings.Contains(string(raw), `"remote"`) || !strings.Contains(string(raw), `"local comment"`) {
		t.Fatalf("per-item choices not applied: %s", raw)
	}
	if strings.Contains(string(raw), `"remote comment"`) || strings.Contains(string(raw), `"content":"local"`) {
		t.Fatalf("unexpected side content in merged annotations: %s", raw)
	}
}

func TestAppPDFBlobConflictMetadataAndThreeActions(t *testing.T) {
	ctx := context.Background()
	for _, action := range []app.ConflictResolveAction{
		app.ConflictActionKeepLocal,
		app.ConflictActionTakeRemote,
		app.ConflictActionSaveAsCopy,
	} {
		t.Run(string(action), func(t *testing.T) {
			clock := websync.NewFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
			a, srv, _, _ := newAppWithServer(t, clock)
			v := a.ActiveVault()
			basePDF := []byte("%PDF-1.4\nbase pdf bytes\n")
			baseRec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", basePDF)
			if err != nil {
				t.Fatalf("StoreBlobObject base: %v", err)
			}
			baseAnn, _ := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{"version":"1.0","annotations":[]}`))
			node, err := a.CreateNode(ctx, vault.CreateNodeInput{
				Kind:    vault.NodeKindDocument,
				DocType: vault.DocTypeFile,
				Title:   "PDF Blob Conflict",
				Payload: &vault.ObjectRef{ObjectID: baseRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: baseRec.ByteSize},
				Sidecars: map[string]vault.ObjectRef{
					vault.SidecarAnnotations: {ObjectID: baseAnn.SHA256, Filename: "annotations.json", MimeType: baseAnn.MediaType, ByteSize: baseAnn.ByteSize},
				},
			})
			if err != nil {
				t.Fatalf("CreateNode: %v", err)
			}
			if _, err := a.SyncNow(ctx); err != nil {
				t.Fatalf("initial sync: %v", err)
			}
			// Local changes the original PDF binary + annotations.
			localPDF := []byte("%PDF-1.4\nlocal pdf bytes\n")
			localRec, err := v.StoreBlobObject(ctx, "paper-local.pdf", "application/pdf", localPDF)
			if err != nil {
				t.Fatalf("StoreBlobObject local: %v", err)
			}
			localAnn, _ := v.StoreBlobObject(ctx, "annotations.json", "application/json", []byte(`{"version":"1.0","annotations":[{"id":"local"}]}`))
			updateLocalNode(t, v, node.ID, func(in *vault.ResolvedNodeInput) {
				in.Payload = &vault.ObjectRef{ObjectID: localRec.SHA256, Filename: "paper-local.pdf", MimeType: "application/pdf", ByteSize: localRec.ByteSize}
				in.Sidecars = map[string]vault.ObjectRef{
					vault.SidecarAnnotations: {ObjectID: localAnn.SHA256, Filename: "annotations.json", MimeType: localAnn.MediaType, ByteSize: localAnn.ByteSize},
				}
			})
			// Remote changes the original PDF binary + annotations.
			remotePDF := []byte("%PDF-1.4\nremote pdf bytes longer\n")
			remoteSHA, remoteSize := storeRemoteBlobOnServer(t, srv, "paper-remote.pdf", "application/pdf", remotePDF)
			remoteData := []byte(`{"version":"1.0","annotations":[{"id":"remote"}]}`)
			remoteAnnSHA, remoteAnnSize := storeRemoteBlobOnServer(t, srv, "annotations.json", "application/json", remoteData)
			remote := fetchRemoteAppNode(t, srv, node.ID)
			remote.Payload = &vault.ObjectRef{ObjectID: remoteSHA, Filename: "paper-remote.pdf", MimeType: "application/pdf", ByteSize: remoteSize}
			remote.SetSidecar(vault.SidecarAnnotations, vault.ObjectRef{ObjectID: remoteAnnSHA, Filename: "annotations.json", MimeType: "application/json", ByteSize: remoteAnnSize})
			remote.Rev++
			remote.UpdatedAt = remote.UpdatedAt.Add(time.Minute)
			putRemoteAppNodeAny(t, srv, remote)
			if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 1 {
				t.Fatalf("conflict sync = %+v err=%v", res, err)
			}
			conflicts, _ := a.ListConflicts(ctx)
			detail, err := a.GetConflictDetail(ctx, conflicts[0].ID)
			if err != nil {
				t.Fatalf("GetConflictDetail: %v", err)
			}
			if detail.File == nil || !detail.File.PayloadConflict || detail.File.AnnotationsOnly {
				t.Fatalf("expected payload conflict detail, got %+v", detail.File)
			}
			if detail.File.Local == nil || detail.File.Remote == nil ||
				detail.File.Local.Filename != "paper-local.pdf" || detail.File.Remote.Filename != "paper-remote.pdf" ||
				detail.File.Local.SHA256 != localRec.SHA256 || detail.File.Remote.SHA256 != remoteSHA ||
				detail.File.Local.ByteSize != int64(len(localPDF)) || detail.File.Remote.ByteSize != int64(len(remotePDF)) ||
				detail.File.Local.UpdatedAt.IsZero() || detail.File.Remote.UpdatedAt.IsZero() {
				t.Fatalf("metadata comparison local=%+v remote=%+v", detail.File.Local, detail.File.Remote)
			}
			resolved, err := a.ResolveConflict(ctx, app.ConflictResolveRequest{
				ConflictID: conflicts[0].ID,
				Action:     action,
				Metadata:   detail.DefaultChoice,
			})
			if err != nil {
				t.Fatalf("ResolveConflict(%s): %v", action, err)
			}
			switch action {
			case app.ConflictActionKeepLocal:
				if resolved.ID != node.ID || resolved.Payload == nil || resolved.Payload.ObjectID != localRec.SHA256 || resolved.SidecarObjectID(vault.SidecarAnnotations) != localAnn.SHA256 {
					t.Fatalf("keep_local node = %+v", resolved)
				}
				if res, err := a.SyncNow(ctx); err != nil || res.Pushed != 1 || res.Conflicts != 0 {
					t.Fatalf("post keep_local sync = %+v err=%v", res, err)
				}
				rn := fetchRemoteAppNode(t, srv, node.ID)
				if rn.Payload == nil || rn.Payload.ObjectID != localRec.SHA256 || rn.SidecarObjectID(vault.SidecarAnnotations) != localAnn.SHA256 {
					t.Fatalf("keep_local did not push local PDF: %+v", rn)
				}
			case app.ConflictActionTakeRemote:
				if resolved.Payload == nil || resolved.Payload.ObjectID != remoteSHA || resolved.SidecarObjectID(vault.SidecarAnnotations) != remoteAnnSHA {
					t.Fatalf("take_remote node = %+v", resolved)
				}
				if !v.HasLocalObject(ctx, remoteSHA) || !v.HasLocalObject(ctx, remoteAnnSHA) {
					t.Fatalf("take_remote did not fetch remote PDF/annotations objects")
				}
				if res, err := a.SyncNow(ctx); err != nil || res.Conflicts != 0 {
					t.Fatalf("post take_remote sync = %+v err=%v", res, err)
				}
			case app.ConflictActionSaveAsCopy:
				if resolved.ID != node.ID || resolved.Payload == nil || resolved.Payload.ObjectID != localRec.SHA256 || resolved.SidecarObjectID(vault.SidecarAnnotations) != localAnn.SHA256 {
					t.Fatalf("save_as_copy altered local original: %+v", resolved)
				}
				nodes, _ := a.ListNodes(ctx, vault.ListFilter{})
				var copyNode *vault.Node
				for i := range nodes {
					if nodes[i].ID != node.ID && nodes[i].DocType == vault.DocTypeFile {
						cp := nodes[i]
						copyNode = &cp
					}
				}
				if copyNode == nil || !strings.HasPrefix(copyNode.Title, "PDF Blob Conflict (conflict ") ||
					copyNode.Payload == nil || copyNode.Payload.ObjectID != remoteSHA ||
					copyNode.SidecarObjectID(vault.SidecarAnnotations) != remoteAnnSHA {
					t.Fatalf("save_as_copy copy node = %+v", copyNode)
				}
				if !v.HasLocalObject(ctx, remoteSHA) || !v.HasLocalObject(ctx, remoteAnnSHA) {
					t.Fatalf("save_as_copy did not fetch remote PDF/annotations objects")
				}
				if res, err := a.SyncNow(ctx); err != nil || res.Pushed < 2 || res.Conflicts != 0 {
					t.Fatalf("post save_as_copy sync = %+v err=%v", res, err)
				}
			}
		})
	}
}
