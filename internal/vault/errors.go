package vault

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jacktea/DocFabric/pkg/kdoc"
)

var (
	// ErrNotVault indicates a directory has no valid vault.json metadata.
	ErrNotVault = errors.New("vault: not a vault directory")
	// ErrVaultExists indicates CreateVault was called on a directory that already has vault.json.
	ErrVaultExists = errors.New("vault: vault already exists")
	// ErrUnsupportedSchema indicates vault.json uses a schema version this build cannot open.
	ErrUnsupportedSchema = errors.New("vault: unsupported schema version")
	// ErrNotFound indicates a node does not exist.
	ErrNotFound = errors.New("vault: node not found")
	// ErrParentNotFound indicates a requested parent node does not exist.
	ErrParentNotFound = errors.New("vault: parent not found")
	// ErrParentDeleted indicates a requested parent node is in the trash.
	ErrParentDeleted = errors.New("vault: parent is deleted")
	// ErrCycle indicates a move would make a node its own ancestor.
	ErrCycle = errors.New("vault: move would create a cycle")
	// ErrInvalidKind indicates a node kind other than folder/document.
	ErrInvalidKind = errors.New("vault: invalid node kind")
	// ErrInvalidDocType indicates a document type other than kdoc/markdown/drawing/file.
	ErrInvalidDocType = errors.New("vault: invalid document type")
	// ErrInvalidTitle indicates an empty or whitespace-only title.
	ErrInvalidTitle = errors.New("vault: title must not be empty")
	// ErrInvalidID indicates a malformed node ID.
	ErrInvalidID = errors.New("vault: invalid node id")
	// ErrIDConflict indicates a caller-supplied node ID is already in use.
	ErrIDConflict = errors.New("vault: node id already exists")
	// ErrInvalidDocument indicates a KDoc document failed schema validation.
	ErrInvalidDocument = errors.New("vault: invalid kdoc document")
	// ErrNotDocument indicates a document-only operation targeted a folder.
	ErrNotDocument = errors.New("vault: node is not a document")
	// ErrFolderHasContent indicates a folder was created or updated with KDoc content.
	ErrFolderHasContent = errors.New("vault: folder nodes cannot have kdoc content")
	// ErrNodeDeleted indicates a metadata/content mutation targeted a soft-deleted node.
	ErrNodeDeleted = errors.New("vault: node is deleted")
	// ErrAlreadyDeleted indicates DeleteNode targeted a node already in the trash.
	ErrAlreadyDeleted = errors.New("vault: node already deleted")
	// ErrNotDeleted indicates RestoreNode targeted a node that is not in the trash.
	ErrNotDeleted = errors.New("vault: node is not deleted")
	// ErrInvalidRestoreStrategy indicates an unknown restore strategy.
	ErrInvalidRestoreStrategy = errors.New("vault: invalid restore strategy")
	// ErrInvalidAsset indicates an asset upload is empty, oversized, or not a supported image.
	ErrInvalidAsset = errors.New("vault: invalid asset")
	// ErrAssetChecksumMismatch indicates streamed asset bytes did not match the expected SHA-256.
	ErrAssetChecksumMismatch = errors.New("vault: asset checksum mismatch")
	// ErrInvalidDrawing indicates an imported drawing snapshot is malformed or unsafe.
	ErrInvalidDrawing = errors.New("vault: invalid drawing snapshot")
	// ErrDrawingNotFound indicates no cached snapshot exists for a drawing revision.
	ErrDrawingNotFound = errors.New("vault: drawing snapshot not found")
	// ErrCapabilityUnsupported indicates a document type does not support an operation.
	ErrCapabilityUnsupported = errors.New("vault: capability unsupported")
	// ErrAssetNotReady indicates a blob asset is not available locally yet.
	ErrAssetNotReady = errors.New("vault: asset not available locally")
	// ErrExtractorNotApplicable lets a registered extractor defer to the next one.
	ErrExtractorNotApplicable = errors.New("vault: content extractor not applicable")
)

// CapabilityUnsupportedError carries the rejected document type and capability.
type CapabilityUnsupportedError struct {
	DocType    DocType
	Capability string
	Message    string
}

func (e *CapabilityUnsupportedError) Error() string {
	if e == nil {
		return ErrCapabilityUnsupported.Error()
	}
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("vault: capability %q is not supported for doc_type %q", e.Capability, e.DocType)
}

// Unwrap allows errors.Is(err, ErrCapabilityUnsupported).
func (e *CapabilityUnsupportedError) Unwrap() error { return ErrCapabilityUnsupported }

// NewCapabilityUnsupportedError builds a structured capability error.
func NewCapabilityUnsupportedError(docType DocType, capability string) error {
	return &CapabilityUnsupportedError{DocType: docType, Capability: capability}
}

// ValidationError carries the KDoc validator issues for an invalid document.
// It unwraps to ErrInvalidDocument.
type ValidationError struct {
	Issues []kdoc.Issue
}

func (e *ValidationError) Error() string {
	if e == nil || len(e.Issues) == 0 {
		return ErrInvalidDocument.Error()
	}
	var b strings.Builder
	b.WriteString(ErrInvalidDocument.Error())
	for i, issue := range e.Issues {
		if i > 0 {
			b.WriteString("; ")
		}
		fmt.Fprintf(&b, "%s %s: %s", issue.Path, issue.Code, issue.Message)
	}
	return b.String()
}

// Unwrap allows errors.Is(err, ErrInvalidDocument).
func (e *ValidationError) Unwrap() error { return ErrInvalidDocument }
