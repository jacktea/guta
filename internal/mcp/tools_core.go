package mcp

import (
	"context"
	"errors"

	"github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/vault"
)

// Core tool names.
const (
	ToolVaultListTree   = "vault_list_tree"
	ToolVaultSearch     = "vault_search"
	ToolDocGetLinks     = "doc_get_links"
	ToolDocRead         = "doc_read"
	ToolDocCreate       = "doc_create"
	ToolDocUpdateMeta   = "doc_update_meta"
	ToolDocPatchBlocks  = "doc_patch_blocks"
	ToolDocUpdateText   = "doc_update_text"
	ToolProposalList    = "proposal_list"
	ToolProposalResolve = "proposal_resolve"
	ToolSyncStatus      = "sync_status"
	ToolSyncTrigger     = "sync_trigger"
	ToolUIOpenDoc       = "ui_open_doc"
	ToolUIOpenDiff      = "ui_open_diff"
)

// UIDriver is the desktop shell port used by UI-related tools. A headless
// runtime (ticket 09) passes nil and ui_open_* return a clear ui_unavailable
// error. The desktop ShellState satisfies this interface structurally.
type UIDriver interface {
	PrepareDocumentApply(ctx context.Context, docID string) error
	ApplyDocument(ctx context.Context, node *vault.Node) (bool, error)
	OpenDocument(ctx context.Context, docID, blockID string) (map[string]any, error)
	OpenDiff(ctx context.Context, proposalID string) (map[string]any, error)
}

// WorkspaceRefresher is an optional capability implemented by the desktop
// shell so non-UI tools can refresh native tree/proposal signals without
// stealing editor focus or opening tabs.
type WorkspaceRefresher interface {
	RefreshWorkspace(ctx context.Context)
}

type coreTools struct {
	app *app.App
	ui  UIDriver
}

// RegisterCoreTools registers the complete ticket-08 core tool set.
func RegisterCoreTools(reg *Registry, a *app.App, ui UIDriver) error {
	if reg == nil {
		return errors.New("mcp: nil registry")
	}
	if a == nil {
		return errors.New("mcp: core tools require an app")
	}
	ct := &coreTools{app: a, ui: ui}
	tools := []struct {
		def ToolDefinition
		fn  ToolHandler
	}{
		{toolVaultListTreeDef(), ct.vaultListTree},
		{toolVaultSearchDef(), ct.vaultSearch},
		{toolDocGetLinksDef(), ct.docGetLinks},
		{toolDocReadDef(), ct.docRead},
		{toolDocCreateDef(), ct.docCreate},
		{toolDocUpdateMetaDef(), ct.docUpdateMeta},
		{toolDocPatchBlocksDef(), ct.docPatchBlocks},
		{toolDocUpdateTextDef(), ct.docUpdateText},
		{toolDocImportDef(), ct.docImport},
		{toolDocExportDef(), ct.docExport},
		{toolProposalListDef(), ct.proposalList},
		{toolProposalResolveDef(), ct.proposalResolve},
		{toolSyncStatusDef(), ct.syncStatus},
		{toolSyncTriggerDef(), ct.syncTrigger},
		{toolUIOpenDocDef(), ct.uiOpenDoc},
		{toolUIOpenDiffDef(), ct.uiOpenDiff},
	}
	for _, t := range tools {
		if err := reg.Register(t.def, t.fn); err != nil {
			return err
		}
	}
	return nil
}
