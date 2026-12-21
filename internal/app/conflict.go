package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
)

// ConflictFieldChoice selects whether a metadata field keeps local or adopts remote.
type ConflictFieldChoice string

const (
	ChoiceLocal  ConflictFieldChoice = "local"
	ChoiceRemote ConflictFieldChoice = "remote"
)

// MetadataMergeChoice selects the winning side for each outer metadata field.
type MetadataMergeChoice struct {
	Title     ConflictFieldChoice `json:"title"`
	ParentID  ConflictFieldChoice `json:"parent_id"`
	SortOrder ConflictFieldChoice `json:"sort_order"`
	Tags      ConflictFieldChoice `json:"tags"`
	DeletedAt ConflictFieldChoice `json:"deleted_at"`
}

// ConflictDetail exposes both sides of one staged sync conflict for UIs/MCP.
type ConflictDetail struct {
	Conflict        websync.Conflict    `json:"conflict"`
	Local           *vault.Node         `json:"local,omitempty"`
	Remote          *vault.Node         `json:"remote,omitempty"`
	MetadataOnly    bool                `json:"metadata_only"`
	ContentConflict bool                `json:"content_conflict"`
	DefaultChoice   MetadataMergeChoice `json:"default_choice"`
}

// ConflictResolveRequest carries the user's metadata choices and merged KDoc.
type ConflictResolveRequest struct {
	ConflictID         string              `json:"conflict_id"`
	Metadata           MetadataMergeChoice `json:"metadata"`
	Kdoc               map[string]any      `json:"kdoc,omitempty"`
	AcceptRemoteDelete bool                `json:"accept_remote_delete,omitempty"`
}

var (
	// ErrConflictNotFound indicates no conflict record matches the requested ID.
	ErrConflictNotFound = errors.New("app: conflict not found")
	// ErrMergedKDocRequired indicates a content conflict needs a merged KDoc body.
	ErrMergedKDocRequired = errors.New("app: merged kdoc is required for content conflict")
)

// DefaultMetadataMergeChoice returns conservative field defaults: local wins
// by default, except deleted_at which defaults to the non-deleted side.
func DefaultMetadataMergeChoice(local, remote *vault.Node) MetadataMergeChoice {
	base := ChoiceLocal
	if local == nil && remote != nil {
		base = ChoiceRemote
	}
	choice := MetadataMergeChoice{
		Title:     base,
		ParentID:  base,
		SortOrder: base,
		Tags:      base,
		DeletedAt: base,
	}
	if remote == nil {
		choice.Title = ChoiceLocal
		choice.ParentID = ChoiceLocal
		choice.SortOrder = ChoiceLocal
		choice.Tags = ChoiceLocal
		choice.DeletedAt = ChoiceLocal
		return choice
	}
	if local == nil {
		return choice
	}
	localDeleted := local.DeletedAt != nil
	remoteDeleted := remote.DeletedAt != nil
	switch {
	case localDeleted && !remoteDeleted:
		choice.DeletedAt = ChoiceRemote
	case !localDeleted && remoteDeleted:
		choice.DeletedAt = ChoiceLocal
	default:
		choice.DeletedAt = base
	}
	return choice
}

// GetConflictDetail loads conflict metadata plus validated local/staged remote nodes.
func (a *App) GetConflictDetail(ctx context.Context, conflictID string) (*ConflictDetail, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	conflicts, err := eng.ListConflicts(ctx)
	if err != nil {
		return nil, err
	}
	var found *websync.Conflict
	id := strings.TrimSpace(conflictID)
	for i := range conflicts {
		if conflicts[i].ID == id {
			cp := conflicts[i]
			found = &cp
			break
		}
	}
	if found == nil {
		return nil, ErrConflictNotFound
	}
	return a.buildConflictDetail(ctx, eng, *found)
}

// GetConflictDetailForNode returns the pending conflict detail for nodeID, if any.
func (a *App) GetConflictDetailForNode(ctx context.Context, nodeID string) (*ConflictDetail, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	c, err := eng.GetConflictForNode(ctx, strings.TrimSpace(nodeID))
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, nil
	}
	return a.buildConflictDetail(ctx, eng, *c)
}

// ListConflictDetails returns details for all conflict records (pending and resolved).
func (a *App) ListConflictDetails(ctx context.Context) ([]ConflictDetail, error) {
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	conflicts, err := eng.ListConflicts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ConflictDetail, 0, len(conflicts))
	for _, c := range conflicts {
		detail, derr := a.buildConflictDetail(ctx, eng, c)
		if derr != nil {
			return nil, derr
		}
		out = append(out, *detail)
	}
	return out, nil
}

func (a *App) buildConflictDetail(ctx context.Context, eng *websync.Engine, c websync.Conflict) (*ConflictDetail, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	local, lerr := v.GetNode(ctx, c.NodeID)
	if lerr != nil {
		if !errors.Is(lerr, vault.ErrNotFound) {
			return nil, lerr
		}
		local = nil
	}
	var remote *vault.Node
	if !c.RemoteDeleted {
		remote, err = eng.LoadConflictRemoteNode(ctx, c)
		if err != nil {
			return nil, err
		}
	}
	metadataOnly := local != nil && remote != nil && local.ContentHash == remote.ContentHash
	contentConflict := !c.RemoteDeleted && remote != nil && (local == nil || local.ContentHash != remote.ContentHash)
	return &ConflictDetail{
		Conflict:        c,
		Local:           local,
		Remote:          remote,
		MetadataOnly:    metadataOnly,
		ContentConflict: contentConflict,
		DefaultChoice:   DefaultMetadataMergeChoice(local, remote),
	}, nil
}

func normalizeChoice(c ConflictFieldChoice, fallback ConflictFieldChoice) (ConflictFieldChoice, error) {
	switch c {
	case "":
		return fallback, nil
	case ChoiceLocal, ChoiceRemote:
		return c, nil
	default:
		return "", fmt.Errorf("app: invalid metadata choice %q", c)
	}
}

func normalizeMetadataChoice(in MetadataMergeChoice, def MetadataMergeChoice) (MetadataMergeChoice, error) {
	var err error
	out := in
	if out.Title, err = normalizeChoice(in.Title, def.Title); err != nil {
		return out, err
	}
	if out.ParentID, err = normalizeChoice(in.ParentID, def.ParentID); err != nil {
		return out, err
	}
	if out.SortOrder, err = normalizeChoice(in.SortOrder, def.SortOrder); err != nil {
		return out, err
	}
	if out.Tags, err = normalizeChoice(in.Tags, def.Tags); err != nil {
		return out, err
	}
	if out.DeletedAt, err = normalizeChoice(in.DeletedAt, def.DeletedAt); err != nil {
		return out, err
	}
	return out, nil
}

func pickNode(choice ConflictFieldChoice, local, remote *vault.Node) *vault.Node {
	if choice == ChoiceRemote && remote != nil {
		return remote
	}
	if local != nil {
		return local
	}
	return remote
}

// ResolveConflict persists the merged node with rev incremented, updates sync
// watermarks, clears the conflict and notifies sync to push on the next cycle.
func (a *App) ResolveConflict(ctx context.Context, req ConflictResolveRequest) (*vault.Node, error) {
	detail, err := a.GetConflictDetail(ctx, req.ConflictID)
	if err != nil {
		return nil, err
	}
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	eng, err := a.ensureEngine()
	if err != nil {
		return nil, err
	}
	c := detail.Conflict
	if detail.Local == nil {
		if detail.Remote == nil {
			return nil, vault.ErrNotFound
		}
		// No local working copy: adopting the staged remote copy resolves the conflict.
		var mod *time.Time
		if err := v.WriteRemoteNode(ctx, detail.Remote, c.RemoteETag, mod); err != nil {
			return nil, err
		}
		if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionRemoteDeletedAccepted); err != nil {
			return nil, err
		}
		node, _ := v.GetNode(ctx, c.NodeID)
		return node, nil
	}

	if c.RemoteDeleted {
		if req.AcceptRemoteDelete {
			if err := v.RemoveLocalNode(ctx, c.NodeID); err != nil {
				return nil, err
			}
			if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionRemoteDeletedAccepted); err != nil {
				return nil, err
			}
			return nil, nil
		}
		// Keep local and re-publish it on next sync.
		choice, nerr := normalizeMetadataChoice(req.Metadata, DefaultMetadataMergeChoice(detail.Local, nil))
		if nerr != nil {
			return nil, nerr
		}
		_ = choice
		resolved, aerr := v.ApplyResolvedNode(ctx, c.NodeID, resolvedInputFromLocal(detail.Local, req.Kdoc))
		if aerr != nil {
			return nil, aerr
		}
		if cerr := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionMerged); cerr != nil {
			return nil, cerr
		}
		return resolved, nil
	}

	choice, err := normalizeMetadataChoice(req.Metadata, detail.DefaultChoice)
	if err != nil {
		return nil, err
	}
	if detail.ContentConflict && req.Kdoc == nil {
		return nil, ErrMergedKDocRequired
	}
	local := detail.Local
	remote := detail.Remote
	if remote == nil {
		return nil, ErrConflictNotFound
	}
	titleNode := pickNode(choice.Title, local, remote)
	parentNode := pickNode(choice.ParentID, local, remote)
	sortNode := pickNode(choice.SortOrder, local, remote)
	tagsNode := pickNode(choice.Tags, local, remote)
	deletedNode := pickNode(choice.DeletedAt, local, remote)

	var parentID *string
	if parentIDVal := parentNode.ParentID; parentIDVal != nil {
		p := *parentIDVal
		parentID = &p
	}
	var deletedAt *time.Time
	var deletedBatch *string
	if deletedNode.DeletedAt != nil {
		t := *deletedNode.DeletedAt
		deletedAt = &t
		if deletedNode.DeletedBatchID != nil {
			b := *deletedNode.DeletedBatchID
			deletedBatch = &b
		}
	}
	input := vault.ResolvedNodeInput{
		Title:          titleNode.Title,
		ParentID:       parentID,
		SortOrder:      sortNode.SortOrder,
		Tags:           append([]string(nil), tagsNode.Tags...),
		DeletedAt:      deletedAt,
		DeletedBatchID: deletedBatch,
		Kdoc:           req.Kdoc,
	}
	resolved, err := v.ApplyResolvedNode(ctx, c.NodeID, input)
	if err != nil {
		return nil, err
	}
	if err := eng.CompleteConflictResolution(ctx, c, websync.ConflictResolutionMerged); err != nil {
		return nil, err
	}
	return resolved, nil
}

func resolvedInputFromLocal(local *vault.Node, kdoc map[string]any) vault.ResolvedNodeInput {
	in := vault.ResolvedNodeInput{
		Title:     local.Title,
		SortOrder: local.SortOrder,
		Tags:      append([]string(nil), local.Tags...),
		Kdoc:      kdoc,
	}
	if local.ParentID != nil {
		p := *local.ParentID
		in.ParentID = &p
	}
	if local.DeletedAt != nil {
		t := *local.DeletedAt
		in.DeletedAt = &t
		if local.DeletedBatchID != nil {
			b := *local.DeletedBatchID
			in.DeletedBatchID = &b
		}
	}
	return in
}
