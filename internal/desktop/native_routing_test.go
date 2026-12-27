package desktop_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/vault"
)

func TestNativeShellRoutesDedicatedPluginsToReusedWebView(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()
	state := desktop.NewShellState(nil)
	rt := &anchorFakeRuntime{}
	state.SetPluginRuntime(rt)
	if _, err := state.CreateVault(ctx, filepath.Join(t.TempDir(), "vault")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	v := state.App().ActiveVault()

	kdocNode, err := state.CreateDocument(ctx, "", "KDoc Note", testDocMap("KDoc body"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	mdNode, err := state.App().CreateMarkdownDocument(ctx, nil, "MD Note", "note.md", []byte("# MD Note\n\nmarkdown body uniqueRouting"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument: %v", err)
	}
	drawNode, err := v.CreateDrawingNode(ctx, vault.CreateDrawingNodeInput{
		Title:      "Routing Board",
		SchemaData: []byte(testDrawingSchema),
		SVGData:    []byte(testDrawingSVG),
		PNGData:    testPNGBytes(t),
	})
	if err != nil {
		t.Fatalf("CreateDrawingNode: %v", err)
	}
	pdfRec, err := v.StoreBlobObject(ctx, "paper.pdf", "application/pdf", []byte("%PDF-1.4\nrouting pdf\n"))
	if err != nil {
		t.Fatalf("StoreBlobObject(pdf): %v", err)
	}
	pdfNode, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Routing PDF",
		Payload: &vault.ObjectRef{
			ObjectID: pdfRec.SHA256, Filename: "paper.pdf", MimeType: "application/pdf", ByteSize: pdfRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(pdf): %v", err)
	}
	genericRec, err := v.StoreBlobObject(ctx, "report.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document", []byte("generic docx bytes"))
	if err != nil {
		t.Fatalf("StoreBlobObject(docx): %v", err)
	}
	genericNode, err := state.App().CreateNode(ctx, vault.CreateNodeInput{
		Kind:    vault.NodeKindDocument,
		DocType: vault.DocTypeFile,
		Title:   "Routing DOCX",
		Payload: &vault.ObjectRef{
			ObjectID: genericRec.SHA256, Filename: "report.docx",
			MimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", ByteSize: genericRec.ByteSize,
		},
	})
	if err != nil {
		t.Fatalf("CreateNode(docx): %v", err)
	}

	testWV := &ui.TestWebView{}
	state.WebView.Set(testWV)
	tt := ui.NewTester(desktop.ShellView(state), 1200, 780)
	mainPoint := ui.Point{X: 900, Y: 420}

	cases := []struct {
		id          string
		docType     string
		wantCard    bool
		wantPayload func(desktop.ActiveNodePayload) bool
	}{
		{
			id: kdocNode.ID, docType: "kdoc",
			wantPayload: func(doc desktop.ActiveNodePayload) bool { return doc.Kdoc != nil },
		},
		{
			id: mdNode.ID, docType: "markdown",
			wantPayload: func(doc desktop.ActiveNodePayload) bool {
				return strings.Contains(doc.MarkdownText, "uniqueRouting") && doc.ObjectURL == "mygo://asset/"+mdNode.Payload.ObjectID
			},
		},
		{
			id: drawNode.ID, docType: "drawing",
			wantPayload: func(doc desktop.ActiveNodePayload) bool {
				return doc.Sidecars[vault.SidecarPreviewSVG].ObjectID != "" && doc.Sidecars[vault.SidecarPreviewPNG].ObjectID != "" && doc.ObjectURL != "" &&
					doc.MimeType == vault.DrawingMimeType
			},
		},
		{
			id: pdfNode.ID, docType: "file",
			wantPayload: func(doc desktop.ActiveNodePayload) bool {
				return doc.MimeType == "application/pdf" && doc.Filename == "paper.pdf" &&
					doc.ObjectURL == "mygo://asset/"+pdfRec.SHA256 && doc.ObjectReady
			},
		},
		{
			id: genericNode.ID, docType: "file", wantCard: true,
			wantPayload: func(doc desktop.ActiveNodePayload) bool {
				return doc.FileCard != nil && doc.FileCard.Filename == "report.docx"
			},
		},
	}

	for _, tc := range cases {
		if _, err := state.OpenTab(ctx, tc.id); err != nil {
			t.Fatalf("OpenTab(%s): %v", tc.docType, err)
		}
		tt.Frame()
		applied := rt.current
		if applied.DocID != tc.id || applied.DocType != tc.docType || !tc.wantPayload(applied) {
			t.Fatalf("active payload for %s = %+v", tc.docType, applied)
		}
		if tc.wantCard {
			if applied.FileCard == nil || !tt.HasText("report.docx") {
				t.Fatalf("generic file %s did not render native file card: payload=%+v texts=%v", tc.id, applied.FileCard, tt.Texts())
			}
			if got := tt.WebViewAt(mainPoint); got != nil {
				t.Fatalf("generic file rendered reused WebView %v instead of native file card", got)
			}
			continue
		}
		if applied.FileCard != nil {
			t.Fatalf("dedicated plugin %s should not attach native FileCard: %+v", tc.docType, applied.FileCard)
		}
		if got := tt.WebViewAt(mainPoint); got != ui.NativeWebView(testWV) {
			t.Fatalf("dedicated plugin %s did not render reused WebView: got %v", tc.docType, got)
		}
	}
}
