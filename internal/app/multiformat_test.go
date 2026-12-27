package app_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jacktea/DocFabric/pkg/kdoc"
	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
)

func TestAppMarkdownTextUpdateProposalsAndCapabilities(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := app.New()
	if _, err := a.CreateVault(ctx, filepath.Join(t.TempDir(), "vault-app-md")); err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	defer a.Close()

	target, err := a.CreateMarkdownDocument(ctx, nil, "Target", "", []byte("# Target\n\n## Two\ntarget"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument(target): %v", err)
	}
	source, err := a.CreateMarkdownDocument(ctx, nil, "Source", "", []byte("# One\n\nalpha uniqueAppSource\n[kdoc](kdoc://doc/"+target.ID+"#sec_2)\n"), nil)
	if err != nil {
		t.Fatalf("CreateMarkdownDocument(source): %v", err)
	}
	if source.Rev != 1 || source.Payload == nil || source.Payload.MimeType != "text/markdown" {
		t.Fatalf("markdown node = %+v", source)
	}
	if err := a.WaitIndexing(ctx); err != nil {
		t.Fatalf("WaitIndexing: %v", err)
	}
	links, err := a.GetDocumentLinks(ctx, source.ID)
	if err != nil {
		t.Fatalf("GetDocumentLinks: %v", err)
	}
	if len(links.Outlinks) != 1 || links.Outlinks[0].DocID != target.ID || links.Outlinks[0].BlockID != "sec_2" {
		t.Fatalf("markdown outlinks = %+v", links.Outlinks)
	}
	_, raw, sections, err := a.ReadMarkdownDocument(ctx, source.ID)
	if err != nil {
		t.Fatalf("ReadMarkdownDocument: %v", err)
	}
	if !strings.Contains(raw, "uniqueAppSource") || len(sections) != 1 || sections[0].BlockID != "sec_1" {
		t.Fatalf("read markdown raw=%q sections=%+v", raw, sections)
	}

	// PatchDocument strictly rejects non-KDoc nodes with capability error.
	_, patchErr := a.PatchDocument(ctx, app.PatchDocumentRequest{
		DocID: source.ID, BaseRev: source.Rev, Mode: app.PatchModePropose,
		Ops: []kdoc.BlockPatchOp{{Op: kdoc.PatchOpInsertAfter, TargetBlockID: "sec_1", Markdown: "x"}},
	})
	var capErr *vault.CapabilityUnsupportedError
	if !errors.Is(patchErr, vault.ErrCapabilityUnsupported) || !errors.As(patchErr, &capErr) || capErr.DocType != vault.DocTypeMarkdown {
		t.Fatalf("PatchDocument(markdown) err = %v, want capability unsupported", patchErr)
	}

	// UpdateMarkdownText default propose, then fresh accept.
	propRes, err := a.UpdateMarkdownText(ctx, app.UpdateTextRequest{
		DocID: source.ID, BaseRev: 1, Text: "# New\n\nbeta uniqueAppUpdated\n",
	})
	if err != nil {
		t.Fatalf("UpdateMarkdownText propose: %v", err)
	}
	if propRes.Mode != app.PatchModePropose || propRes.Proposal == nil || propRes.Proposal.Kind != app.ProposalKindText || propRes.Proposal.TargetText == "" {
		t.Fatalf("text proposal result = %+v", propRes)
	}
	if node, _ := a.GetNode(ctx, source.ID); node.Rev != 1 {
		t.Fatalf("propose mutated rev to %d", node.Rev)
	}
	resolved, err := a.ResolveProposal(ctx, app.ProposalResolveRequest{ProposalID: propRes.Proposal.ID, Action: "accept"})
	if err != nil {
		t.Fatalf("ResolveProposal(text fresh): %v", err)
	}
	if resolved.Status != "accepted" || resolved.Rev != 2 || resolved.Node == nil || resolved.Node.Payload == nil {
		t.Fatalf("fresh text resolve = %+v", resolved)
	}
	_, raw, _, _ = a.ReadMarkdownDocument(ctx, source.ID)
	if !strings.Contains(raw, "uniqueAppUpdated") {
		t.Fatalf("fresh resolve text = %q", raw)
	}
	resp, err := a.Search(ctx, vault.SearchRequest{Query: "uniqueAppUpdated"})
	if err != nil || len(resp.Results) == 0 {
		t.Fatalf("updated text not searchable: resp=%+v err=%v", resp, err)
	}

	// Apply mode with stale base_rev.
	applied, err := a.UpdateMarkdownText(ctx, app.UpdateTextRequest{
		DocID: source.ID, BaseRev: 2, Mode: app.PatchModeApply, Text: "# Third\n\nlocal uniqueAppLocal\n",
	})
	if err != nil || applied.Rev != 3 || applied.Node == nil {
		t.Fatalf("UpdateMarkdownText apply = %+v err=%v", applied, err)
	}
	if _, err := a.UpdateMarkdownText(ctx, app.UpdateTextRequest{
		DocID: source.ID, BaseRev: 2, Mode: app.PatchModeApply, Text: "stale",
	}); !errors.As(err, new(*app.StaleRevisionError)) {
		t.Fatalf("stale apply err = %v, want StaleRevisionError", err)
	}

	// Stale text proposal requires explicit merged_text resolution.
	staleProp, err := a.UpdateMarkdownText(ctx, app.UpdateTextRequest{
		DocID: source.ID, BaseRev: 3, Text: "# Proposed\n\nproposed uniqueAppProposed\n",
	})
	if err != nil {
		t.Fatalf("UpdateMarkdownText stale proposal: %v", err)
	}
	if _, err := a.UpdateMarkdownText(ctx, app.UpdateTextRequest{
		DocID: source.ID, BaseRev: 3, Mode: app.PatchModeApply, Text: "# Local\n\nlocal2 uniqueAppLocal2\n",
	}); err != nil {
		t.Fatalf("local apply after propose: %v", err)
	}
	staleRes, err := a.ResolveProposal(ctx, app.ProposalResolveRequest{ProposalID: staleProp.Proposal.ID, Action: "accept"})
	if err != nil {
		t.Fatalf("ResolveProposal(stale text): %v", err)
	}
	if staleRes.Status != "stale" || !staleRes.Stale || !staleRes.RequiresMerge || staleRes.CurrentRev != 4 {
		t.Fatalf("stale text resolve = %+v", staleRes)
	}
	mergedText := "# Merged\n\nmerged uniqueAppMerged\n"
	expected := int64(4)
	mergedRes, err := a.ResolveProposal(ctx, app.ProposalResolveRequest{
		ProposalID: staleProp.Proposal.ID, Action: "accept", MergedText: &mergedText, ExpectedRev: &expected,
	})
	if err != nil {
		t.Fatalf("ResolveProposal(merged text): %v", err)
	}
	if mergedRes.Status != "accepted" || !mergedRes.Merged || mergedRes.Rev != 5 {
		t.Fatalf("merged text resolve = %+v", mergedRes)
	}
	_, raw, _, _ = a.ReadMarkdownDocument(ctx, source.ID)
	if !strings.Contains(raw, "uniqueAppMerged") {
		t.Fatalf("merged text = %q", raw)
	}

	// Text update on KDoc is rejected with capability error.
	kdocDoc, err := a.CreateDocument(ctx, nil, "KDoc", sampleKDoc("body"))
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := a.UpdateMarkdownText(ctx, app.UpdateTextRequest{DocID: kdocDoc.ID, BaseRev: 1, Text: "x"}); !errors.Is(err, vault.ErrCapabilityUnsupported) {
		t.Fatalf("UpdateMarkdownText(kdoc) err = %v, want ErrCapabilityUnsupported", err)
	}
	if _, err := a.UpdateMarkdownText(ctx, app.UpdateTextRequest{DocID: kdocDoc.ID, BaseRev: 1, Mode: app.PatchModePropose, Text: "x"}); !errors.Is(err, vault.ErrCapabilityUnsupported) {
		t.Fatalf("UpdateMarkdownText(kdoc propose) err = %v, want ErrCapabilityUnsupported", err)
	}
}
