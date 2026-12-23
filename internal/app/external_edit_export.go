package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jacktea/gota/internal/vault"
)

func copyReaderWithHash(ctx context.Context, dst io.Writer, src io.Reader) (string, int64, error) {
	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if ctx != nil && ctx.Err() != nil {
			return "", total, ctx.Err()
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return "", total, werr
			}
			_, _ = hasher.Write(buf[:n])
			total += int64(n)
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return "", total, rerr
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), total, nil
}

// copyAssetToFileAtomic streams src into a temp file beside target, computing
// SHA-256 and byte count, fsyncs it, then atomically renames it into place.
// Failed copies never leave a partial target or temp file behind.
func copyAssetToFileAtomic(ctx context.Context, src io.Reader, target string) (string, int64, error) {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".gota-copy-*.tmp")
	if err != nil {
		return "", 0, fmt.Errorf("app: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		_ = tmp.Close()
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	sha, size, err := copyReaderWithHash(ctx, tmp, src)
	if err != nil {
		return "", size, err
	}
	if err := tmp.Sync(); err != nil {
		return "", size, fmt.Errorf("app: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", size, fmt.Errorf("app: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", size, fmt.Errorf("app: install file: %w", err)
	}
	renamed = true
	return sha, size, nil
}

func exportObjectToFile(ctx context.Context, v *vault.Vault, objectID, target string) error {
	of, err := v.OpenObject(ctx, objectID)
	if err != nil {
		return err
	}
	defer func() { _ = of.Close() }()
	if _, _, err := copyAssetToFileAtomic(ctx, of, target); err != nil {
		return fmt.Errorf("app: copy external edit object: %w", err)
	}
	return nil
}

// ExportNodeOriginalFile copies a node's original payload Object out to outPath. If
// outPath is a directory or ends with a path separator, the payload filename is
// appended.
func (a *App) ExportNodeOriginalFile(ctx context.Context, nodeID, outPath string) (*OriginalFileExportResult, error) {
	v, err := a.requireVault()
	if err != nil {
		return nil, err
	}
	node, err := v.GetNode(ctx, strings.TrimSpace(nodeID))
	if err != nil {
		return nil, err
	}
	if node.Kind != vault.NodeKindDocument || node.Payload == nil {
		return nil, ErrExternalEditUnsupported
	}
	filename, err := sanitizeExternalEditFilename(node.Payload.Filename)
	if err != nil {
		return nil, err
	}
	dest := strings.TrimSpace(outPath)
	if dest == "" {
		return nil, ErrExportOutPathRequired
	}
	if strings.HasSuffix(dest, string(filepath.Separator)) || strings.HasSuffix(dest, "/") {
		dest = filepath.Join(dest, filename)
	} else if info, statErr := os.Stat(dest); statErr == nil && info.IsDir() {
		dest = filepath.Join(dest, filename)
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absDest), 0o755); err != nil {
		return nil, err
	}
	of, err := v.OpenObject(ctx, node.Payload.ObjectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = of.Close() }()
	sha, size, err := copyAssetToFileAtomic(ctx, of, absDest)
	if err != nil {
		return nil, err
	}
	return &OriginalFileExportResult{
		NodeID:    node.ID,
		Filename:  filename,
		OutPath:   absDest,
		MediaType: node.Payload.MimeType,
		ByteSize:  size,
		SHA256:    sha,
	}, nil
}
