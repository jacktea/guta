package websync

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jacktea/guta/internal/vault"
)

// ConflictTier classifies per-Document-Type conflict resolution strategy.
type ConflictTier string

const (
	// ConflictTierKDoc uses the dual-layer KDoc merge (kdoc-diff + metadata).
	ConflictTierKDoc ConflictTier = "kdoc"
	// ConflictTierMarkdown uses text diff merge over the Markdown payload object.
	ConflictTierMarkdown ConflictTier = "markdown"
	// ConflictTierDrawing uses dual-SVG visual comparison slots.
	ConflictTierDrawing ConflictTier = "drawing"
	// ConflictTierPDFAnnotations indicates only the PDF annotations sidecar differs.
	ConflictTierPDFAnnotations ConflictTier = "pdf_annotations"
	// ConflictTierFileMetadata indicates generic choose-one / fork-copy comparison.
	ConflictTierFileMetadata ConflictTier = "file_metadata"
)

// IsConflictTierValid reports whether tier is a known conflict tier.
func IsConflictTierValid(tier string) bool {
	switch ConflictTier(strings.TrimSpace(tier)) {
	case ConflictTierKDoc, ConflictTierMarkdown, ConflictTierDrawing, ConflictTierPDFAnnotations, ConflictTierFileMetadata:
		return true
	default:
		return false
	}
}

// ConflictKind classifies a staged sync conflict for ticket 07 merge UIs.
type ConflictKind string

const (
	// ConflictContent means both sides changed and content_hash differs.
	ConflictContent ConflictKind = "content"
	// ConflictMetadata means both sides changed but content_hash is equal (metadata-only).
	ConflictMetadata ConflictKind = "metadata"
	// ConflictRemoteDeleted means remote physically deleted while local had changes.
	ConflictRemoteDeleted ConflictKind = "remote_deleted"
)

// Conflict is persisted metadata describing a remote copy staged under
// .vault/conflicts/ while the local working copy was left untouched.
type Conflict struct {
	ID                       string       `json:"id"`
	NodeID                   string       `json:"node_id"`
	Kind                     ConflictKind `json:"kind"`
	LocalContentHash         string       `json:"local_content_hash"`
	RemoteContentHash        string       `json:"remote_content_hash"`
	LocalFileSHA256          string       `json:"local_file_sha256"`
	RemoteFileSHA256         string       `json:"remote_file_sha256"`
	LocalRev                 int64        `json:"local_rev"`
	RemoteETag               string       `json:"remote_etag,omitempty"`
	LocalPath                string       `json:"local_path"`
	RemoteFile               string       `json:"remote_file,omitempty"`
	StagedPath               string       `json:"staged_path,omitempty"`
	RemoteDeleted            bool         `json:"remote_deleted,omitempty"`
	DocType                  string       `json:"doc_type,omitempty"`
	Tier                     ConflictTier `json:"tier,omitempty"`
	LocalPayloadObjectID      string       `json:"local_payload_object_id,omitempty"`
	RemotePayloadObjectID     string       `json:"remote_payload_object_id,omitempty"`
	LocalAnnotationsObjectID  string       `json:"local_annotations_object_id,omitempty"`
	RemoteAnnotationsObjectID string       `json:"remote_annotations_object_id,omitempty"`
	LocalPreviewSVGObjectID   string       `json:"local_preview_svg_object_id,omitempty"`
	RemotePreviewSVGObjectID  string       `json:"remote_preview_svg_object_id,omitempty"`
	LocalPreviewPNGObjectID   string       `json:"local_preview_png_object_id,omitempty"`
	RemotePreviewPNGObjectID  string       `json:"remote_preview_png_object_id,omitempty"`
	AnnotationsOnly           bool         `json:"annotations_only,omitempty"`
	PayloadConflict           bool         `json:"payload_conflict,omitempty"`
	CreatedAt                time.Time    `json:"created_at"`
	Resolved                 bool         `json:"resolved,omitempty"`
}

// ConflictStore persists conflict metadata and staged remote envelopes under
// <vault root>/.vault/conflicts/.
type ConflictStore struct {
	mu     sync.Mutex
	root   string
	dir    string
	index  string
	cipher vault.BlobCipher
}

// NewConflictStore creates a conflict store rooted at the vault root.
func NewConflictStore(vaultRoot string, cipher vault.BlobCipher) *ConflictStore {
	dir := filepath.Join(vaultRoot, vault.RuntimeDirName, "conflicts")
	if cipher == nil {
		cipher = vault.NoopCipher{}
	}
	return &ConflictStore{
		root: vaultRoot,
		dir:  dir,
		// Conflict metadata lives beside the staging directory so the conflicts
		// directory contains only staged remote <node>.remote.<ts>.json copies.
		index:  filepath.Join(vaultRoot, vault.RuntimeDirName, "conflicts_index.json"),
		cipher: cipher,
	}
}

// Dir returns the absolute conflict staging directory.
func (s *ConflictStore) Dir() string { return s.dir }

func (s *ConflictStore) loadLocked() ([]Conflict, error) {
	raw, err := os.ReadFile(s.index)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("websync: read conflicts index: %w", err)
	}
	var list []Conflict
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("websync: parse conflicts index: %w", err)
	}
	return list, nil
}

func (s *ConflictStore) saveLocked(list []Conflict) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.index), 0o755); err != nil {
		return err
	}
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		return list[i].ID < list[j].ID
	})
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.index), "conflicts-index-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, s.index); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// List returns all conflict records ordered by creation time.
func (s *ConflictStore) List() ([]Conflict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		return list[i].ID < list[j].ID
	})
	return list, nil
}

// PendingForNode returns the pending conflict for a node, if any.
func (s *ConflictStore) PendingForNode(nodeID string) (*Conflict, error) {
	list, err := s.List()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].NodeID == nodeID && !list[i].Resolved {
			cp := list[i]
			return &cp, nil
		}
	}
	return nil, nil
}

// PendingCount returns the number of unresolved conflicts.
func (s *ConflictStore) PendingCount() int {
	list, err := s.List()
	if err != nil {
		return 0
	}
	n := 0
	for _, c := range list {
		if !c.Resolved {
			n++
		}
	}
	return n
}

// Stage writes the remote canonical envelope bytes through BlobCipher and
// records conflict metadata. Duplicate pending conflicts for the same node and
// remote snapshot return the existing record with created=false.
func (s *ConflictStore) Stage(rec Conflict, remotePlaintext []byte, now time.Time) (Conflict, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return Conflict{}, false, err
	}
	list, err := s.loadLocked()
	if err != nil {
		return Conflict{}, false, err
	}
	for _, existing := range list {
		if existing.Resolved || existing.NodeID != rec.NodeID {
			continue
		}
		if existing.RemoteDeleted && rec.RemoteDeleted {
			return existing, false, nil
		}
		if !existing.RemoteDeleted && !rec.RemoteDeleted && existing.RemoteFileSHA256 != "" && existing.RemoteFileSHA256 == rec.RemoteFileSHA256 {
			return existing, false, nil
		}
	}
	now = now.UTC()
	if rec.ID == "" {
		rec.ID = fmt.Sprintf("c_%s_%d", rec.NodeID, now.UnixNano())
	}
	rec.CreatedAt = now
	rec.LocalPath = filepath.ToSlash(filepath.Join(vault.NodesDirName, vault.NodeFilename(rec.NodeID)))
	if !rec.RemoteDeleted && len(remotePlaintext) > 0 {
		filename := fmt.Sprintf("%s.remote.%s.json", rec.NodeID, now.Format("20060102T150405.000000000Z"))
		sealed, err := s.cipher.Encrypt(remotePlaintext)
		if err != nil {
			return Conflict{}, false, err
		}
		if err := writeAtomicFile(s.dir, filepath.Join(s.dir, filename), sealed); err != nil {
			return Conflict{}, false, err
		}
		rec.RemoteFile = filename
		rec.StagedPath = filepath.ToSlash(filepath.Join(vault.RuntimeDirName, "conflicts", filename))
	}
	// Keep at most one pending conflict per node: remove older pending records/files.
	kept := make([]Conflict, 0, len(list)+1)
	for _, existing := range list {
		if !existing.Resolved && existing.NodeID == rec.NodeID {
			if existing.RemoteFile != "" {
				_ = os.Remove(filepath.Join(s.dir, existing.RemoteFile))
			}
			continue
		}
		kept = append(kept, existing)
	}
	kept = append(kept, rec)
	if err := s.saveLocked(kept); err != nil {
		return Conflict{}, false, err
	}
	return rec, true, nil
}

// LoadRemote returns the decrypted staged remote envelope bytes.
func (s *ConflictStore) LoadRemote(c Conflict) ([]byte, error) {
	if c.RemoteFile == "" {
		return nil, errors.New("websync: conflict has no staged remote file")
	}
	raw, err := os.ReadFile(filepath.Join(s.dir, c.RemoteFile))
	if err != nil {
		return nil, fmt.Errorf("websync: read staged conflict %s: %w", c.RemoteFile, err)
	}
	plaintext, err := s.cipher.Decrypt(raw)
	if err != nil {
		return nil, fmt.Errorf("websync: decrypt staged conflict %s: %w", c.RemoteFile, err)
	}
	return plaintext, nil
}

// Clear removes a conflict record and its staged remote file.
func (s *ConflictStore) Clear(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.loadLocked()
	if err != nil {
		return err
	}
	out := make([]Conflict, 0, len(list))
	for _, c := range list {
		if c.ID == id {
			if c.RemoteFile != "" {
				_ = os.Remove(filepath.Join(s.dir, c.RemoteFile))
			}
			continue
		}
		out = append(out, c)
	}
	return s.saveLocked(out)
}

// MarkResolved marks a conflict resolved while keeping its metadata record.
func (s *ConflictStore) MarkResolved(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.loadLocked()
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].ID == id {
			list[i].Resolved = true
			return s.saveLocked(list)
		}
	}
	return nil
}

// RefreshPendingCount returns the pending conflict count.
func (e *Engine) refreshConflictCount() int {
	if e == nil || e.conflicts == nil {
		return 0
	}
	return e.conflicts.PendingCount()
}

func writeAtomicFile(tmpDir, target string, data []byte) error {
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(tmpDir, "write-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(name, target); err != nil {
		cleanup()
		return err
	}
	return nil
}

// ParseRemoteNode validates a remote envelope against KDoc V1 and node
// invariants. It returns the normalized node and its canonical file SHA-256.
func ParseRemoteNode(raw []byte, expectedID string) (*vault.Node, string, error) {
	var node vault.Node
	if err := json.Unmarshal(raw, &node); err != nil {
		return nil, "", fmt.Errorf("websync: parse remote node: %w", err)
	}
	if expectedID != "" && node.ID != expectedID {
		return nil, "", fmt.Errorf("websync: remote node id %q does not match %q", node.ID, expectedID)
	}
	if node.Tags == nil {
		node.Tags = []string{}
	}
	if err := vault.ValidateNodeInvariants(&node); err != nil {
		return nil, "", fmt.Errorf("websync: invalid remote node %s: %w", node.ID, err)
	}
	canonical, err := vault.CanonicalEnvelopeJSON(&node)
	if err != nil {
		return nil, "", err
	}
	return &node, vault.SumSHA256Hex(canonical), nil
}

// StagedRemotePath returns the absolute staged path for a conflict.
func (s *ConflictStore) StagedRemotePath(c Conflict) string {
	if c.RemoteFile == "" {
		return ""
	}
	return filepath.Join(s.dir, c.RemoteFile)
}

// IsConflictKindValid reports whether a string is a known conflict kind.
func IsConflictKindValid(kind string) bool {
	switch ConflictKind(strings.TrimSpace(kind)) {
	case ConflictContent, ConflictMetadata, ConflictRemoteDeleted:
		return true
	default:
		return false
	}
}

// decorateConflict fills per-Document-Type tier classification and object slots.
// It may return an adjusted ConflictKind (PDF annotations-only conflicts are
// content conflicts even though the PDF payload/content_hash is unchanged).
func decorateConflict(rec *Conflict, local, remote *vault.Node, kind ConflictKind) ConflictKind {
	node := local
	if node == nil {
		node = remote
	}
	docType := vault.DocType("")
	if node != nil {
		docType = node.EffectiveDocType()
	}
	rec.DocType = string(docType)
	if local != nil {
		rec.LocalPayloadObjectID = payloadObjectID(local)
		rec.LocalAnnotationsObjectID = local.SidecarObjectID(vault.SidecarAnnotations)
		rec.LocalPreviewSVGObjectID = local.SidecarObjectID(vault.SidecarPreviewSVG)
		rec.LocalPreviewPNGObjectID = local.SidecarObjectID(vault.SidecarPreviewPNG)
	}
	if remote != nil {
		rec.RemotePayloadObjectID = payloadObjectID(remote)
		rec.RemoteAnnotationsObjectID = remote.SidecarObjectID(vault.SidecarAnnotations)
		rec.RemotePreviewSVGObjectID = remote.SidecarObjectID(vault.SidecarPreviewSVG)
		rec.RemotePreviewPNGObjectID = remote.SidecarObjectID(vault.SidecarPreviewPNG)
	}
	rec.PayloadConflict = local != nil && remote != nil && rec.LocalPayloadObjectID != rec.RemotePayloadObjectID
	annotationsDiffer := local != nil && remote != nil && rec.LocalAnnotationsObjectID != rec.RemoteAnnotationsObjectID
	switch docType {
	case vault.DocTypeKDoc:
		rec.Tier = ConflictTierKDoc
	case vault.DocTypeMarkdown:
		rec.Tier = ConflictTierMarkdown
	case vault.DocTypeDrawing:
		rec.Tier = ConflictTierDrawing
	case vault.DocTypeFile:
		if rec.AnnotationsOnly {
			rec.Tier = ConflictTierPDFAnnotations
		} else {
			rec.Tier = ConflictTierFileMetadata
		}
	default:
		// Unknown doc_type falls back to generic choose-one / fork-copy conflict handling.
		rec.Tier = ConflictTierFileMetadata
	}
	if !rec.RemoteDeleted && docType == vault.DocTypeFile && annotationsDiffer && !rec.PayloadConflict && (isPDFNode(local) || isPDFNode(remote)) {
		rec.AnnotationsOnly = true
		rec.Tier = ConflictTierPDFAnnotations
		kind = ConflictContent
	}
	return kind
}

func payloadObjectID(node *vault.Node) string {
	if node == nil || node.Payload == nil {
		return ""
	}
	return node.Payload.ObjectID
}

func isPDFNode(node *vault.Node) bool {
	if node == nil || node.Payload == nil {
		return false
	}
	mime := strings.ToLower(strings.TrimSpace(node.Payload.MimeType))
	if mime == "application/pdf" {
		return true
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(node.Payload.Filename)), ".pdf")
}
