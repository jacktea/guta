package vault

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/jacktea/DocFabric/pkg/kdoc"
)

// NodeFileSuffix is the stable extension for all node envelope files.
const NodeFileSuffix = ".kdoc.json"

// NodeKind distinguishes pure folders from documents in the unified tree.
// Both kinds may act as a parent (Page-as-Folder).
type NodeKind string

const (
	NodeKindFolder   NodeKind = "folder"
	NodeKindDocument NodeKind = "document"
)

// Node is the unified envelope stored at docs/<id>.kdoc.json.
// Folder nodes have Kdoc == nil and ContentHash == "".
type Node struct {
	ID             string         `json:"id"`
	Kind           NodeKind       `json:"kind"`
	Title          string         `json:"title"`
	ParentID       *string        `json:"parent_id"`
	SortOrder      int64          `json:"sort_order"`
	Tags           []string       `json:"tags"`
	Rev            int64          `json:"rev"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	DeletedAt      *time.Time     `json:"deleted_at"`
	DeletedBatchID *string        `json:"deleted_batch_id"`
	ContentHash    string         `json:"content_hash"`
	Kdoc           map[string]any `json:"kdoc"`
}

// IsDeleted reports whether the node is in the soft-delete trash.
func (n *Node) IsDeleted() bool { return n != nil && n.DeletedAt != nil }

// IsFolder reports whether the node is a pure folder.
func (n *Node) IsFolder() bool { return n != nil && n.Kind == NodeKindFolder }

// EmptyDocument returns a minimal schema-valid empty KDoc V1 document.
func EmptyDocument() map[string]any {
	return map[string]any{
		"schema":  "kdoc",
		"version": float64(1),
		"type":    "document",
		"content": []any{},
	}
}

// NormalizeKDoc round-trips a KDoc value through JSON so numbers use the
// float64 representation expected by the KDoc schema validator and all
// non-JSON types are rejected early.
func NormalizeKDoc(doc map[string]any) (map[string]any, error) {
	if doc == nil {
		return nil, nil
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	if out == nil {
		return nil, fmt.Errorf("%w: document must be a JSON object", ErrInvalidDocument)
	}
	return out, nil
}

// ValidateKDoc validates a KDoc document against the formal KDoc V1 schema.
// Invalid documents return a *ValidationError wrapping ErrInvalidDocument.
func ValidateKDoc(doc map[string]any) error {
	normalized, err := NormalizeKDoc(doc)
	if err != nil {
		return err
	}
	if normalized == nil {
		return &ValidationError{Issues: []kdoc.Issue{{Path: "", Code: "schema", Message: "must be object"}}}
	}
	verdict, issues := kdoc.NewFormal().Validate(normalized)
	if verdict != kdoc.VerdictValid {
		return &ValidationError{Issues: issues}
	}
	return nil
}
