package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jacktea/DocFabric/pkg/transfer"
)

var drawingIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// DrawingSnapshot is the local cache metadata for one imported drawing revision.
// Binary snapshot payloads (SVG/PNG/ViewSchema) live beside it under
// .vault/cache/drawings/<drawingID>/v<version>/.
type DrawingSnapshot struct {
	DrawingID     string    `json:"drawing_id"`
	Version       int64     `json:"version"`
	Title         string    `json:"title,omitempty"`
	WidthPx       int       `json:"width_px,omitempty"`
	HeightPx      int       `json:"height_px,omitempty"`
	ExtractedText string    `json:"extracted_text,omitempty"`
	HasSchema     bool      `json:"has_schema"`
	HasSVG        bool      `json:"has_svg"`
	HasPNG        bool      `json:"has_png"`
	SchemaSHA256  string    `json:"schema_sha256,omitempty"`
	SVGSHA256     string    `json:"svg_sha256,omitempty"`
	PNGSHA256     string    `json:"png_sha256,omitempty"`
	SchemaBytes   int       `json:"schema_bytes,omitempty"`
	SVGBytes      int       `json:"svg_bytes,omitempty"`
	PNGBytes      int       `json:"png_bytes,omitempty"`
	StoredAt      time.Time `json:"stored_at"`
}

// DrawingInput carries snapshot artifacts extracted from .dfpkg or Markdown ZIP
// imports for one drawing revision.
type DrawingInput struct {
	DrawingID     string
	Version       int64
	Title         string
	WidthPx       int
	HeightPx      int
	ExtractedText string
	SchemaData    []byte
	SVGData       []byte
	PNGData       []byte
}

// DrawingData is the full cached snapshot payload for one drawing revision.
type DrawingData struct {
	Snapshot DrawingSnapshot
	Schema   []byte
	SVG      []byte
	PNG      []byte
}

// IsValidDrawingID reports whether id matches the KDoc drawingId lexical rules.
func IsValidDrawingID(id string) bool { return drawingIDPattern.MatchString(id) }

func drawingDir(v *Vault, drawingID string) string {
	return filepath.Join(v.RuntimeDir(), "cache", "drawings", drawingID)
}

func drawingVersionDir(v *Vault, drawingID string, version int64) string {
	return filepath.Join(drawingDir(v, drawingID), fmt.Sprintf("v%d", version))
}

// StoreDrawing caches SVG/PNG/ViewSchema snapshots for a drawing revision.
// Unsafe SVG snapshots are rejected; callers may retry with PNG-only data.
func (v *Vault) StoreDrawing(ctx context.Context, in DrawingInput) (*DrawingSnapshot, error) {
	if !IsValidDrawingID(in.DrawingID) {
		return nil, fmt.Errorf("%w: invalid drawing id %q", ErrInvalidDrawing, in.DrawingID)
	}
	if in.Version < 1 {
		return nil, fmt.Errorf("%w: invalid drawing version %d", ErrInvalidDrawing, in.Version)
	}
	if len(in.SchemaData) == 0 && len(in.SVGData) == 0 && len(in.PNGData) == 0 {
		return nil, fmt.Errorf("%w: drawing %s v%d has no snapshot data", ErrInvalidDrawing, in.DrawingID, in.Version)
	}
	if len(in.SVGData) > 0 {
		if err := transfer.ValidateDrawingSVG(in.SVGData); err != nil {
			return nil, fmt.Errorf("%w: drawing %s v%d svg: %v", ErrInvalidDrawing, in.DrawingID, in.Version, err)
		}
	}
	if len(in.PNGData) > 0 && !hasPNGMagic(in.PNGData) {
		return nil, fmt.Errorf("%w: drawing %s v%d png payload is invalid", ErrInvalidDrawing, in.DrawingID, in.Version)
	}
	if len(in.SchemaData) > transfer.MaxDrawingSchemaBytes {
		return nil, fmt.Errorf("%w: drawing schema exceeds %d bytes", ErrInvalidDrawing, transfer.MaxDrawingSchemaBytes)
	}
	if len(in.SVGData) > transfer.MaxDrawingSvgBytes {
		return nil, fmt.Errorf("%w: drawing svg exceeds %d bytes", ErrInvalidDrawing, transfer.MaxDrawingSvgBytes)
	}
	if len(in.PNGData) > transfer.MaxDrawingPngBytes {
		return nil, fmt.Errorf("%w: drawing png exceeds %d bytes", ErrInvalidDrawing, transfer.MaxDrawingPngBytes)
	}
	_ = ctx

	v.mu.Lock()
	defer v.mu.Unlock()

	snap := DrawingSnapshot{
		DrawingID:     in.DrawingID,
		Version:       in.Version,
		Title:         strings.TrimSpace(in.Title),
		WidthPx:       in.WidthPx,
		HeightPx:      in.HeightPx,
		ExtractedText: in.ExtractedText,
		HasSchema:     len(in.SchemaData) > 0,
		HasSVG:        len(in.SVGData) > 0,
		HasPNG:        len(in.PNGData) > 0,
		StoredAt:      v.now(),
	}
	if snap.HasSchema {
		snap.SchemaSHA256 = SumSHA256Hex(in.SchemaData)
		snap.SchemaBytes = len(in.SchemaData)
	}
	if snap.HasSVG {
		snap.SVGSHA256 = SumSHA256Hex(in.SVGData)
		snap.SVGBytes = len(in.SVGData)
	}
	if snap.HasPNG {
		snap.PNGSHA256 = SumSHA256Hex(in.PNGData)
		snap.PNGBytes = len(in.PNGData)
	}

	dir := drawingVersionDir(v, in.DrawingID, in.Version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("vault: create drawing cache dir: %w", err)
	}
	if len(in.SchemaData) > 0 {
		if err := writeFileAtomic(v.tempDir(), filepath.Join(dir, "schema.json"), in.SchemaData); err != nil {
			return nil, fmt.Errorf("vault: write drawing schema: %w", err)
		}
	}
	if len(in.SVGData) > 0 {
		if err := writeFileAtomic(v.tempDir(), filepath.Join(dir, "snapshot.svg"), in.SVGData); err != nil {
			return nil, fmt.Errorf("vault: write drawing svg: %w", err)
		}
	}
	if len(in.PNGData) > 0 {
		if err := writeFileAtomic(v.tempDir(), filepath.Join(dir, "snapshot.png"), in.PNGData); err != nil {
			return nil, fmt.Errorf("vault: write drawing png: %w", err)
		}
	}
	metaRaw, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("vault: encode drawing snapshot metadata: %w", err)
	}
	if err := writeFileAtomic(v.tempDir(), filepath.Join(dir, "meta.json"), metaRaw); err != nil {
		return nil, fmt.Errorf("vault: write drawing metadata: %w", err)
	}
	out := snap
	return &out, nil
}

// GetDrawing loads the snapshot payloads for one drawing revision. Active Node
// Envelope embedded_drawing sidecar objects are preferred; historical read-only
// .vault/cache/drawings snapshots remain as a backward-compatible fallback.
func (v *Vault) GetDrawing(ctx context.Context, drawingID string, version int64) (*DrawingData, error) {
	if !IsValidDrawingID(drawingID) {
		return nil, fmt.Errorf("%w: invalid drawing id %q", ErrInvalidDrawing, drawingID)
	}
	if version < 1 {
		return nil, fmt.Errorf("%w: invalid drawing version %d", ErrInvalidDrawing, version)
	}
	if data, err := embeddedDrawingData(ctx, v, drawingID, version); err == nil {
		return data, nil
	} else if !errors.Is(err, ErrDrawingNotFound) {
		return nil, err
	}
	return v.getCachedDrawing(ctx, drawingID, version)
}

func (v *Vault) getCachedDrawing(ctx context.Context, drawingID string, version int64) (*DrawingData, error) {
	_ = ctx
	v.mu.RLock()
	defer v.mu.RUnlock()
	dir := drawingVersionDir(v, drawingID, version)
	metaRaw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrDrawingNotFound
		}
		return nil, fmt.Errorf("vault: read drawing metadata: %w", err)
	}
	var snap DrawingSnapshot
	if err := json.Unmarshal(metaRaw, &snap); err != nil {
		return nil, fmt.Errorf("vault: parse drawing metadata: %w", err)
	}
	data := &DrawingData{Snapshot: snap}
	if snap.HasSchema {
		raw, err := os.ReadFile(filepath.Join(dir, "schema.json"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				snap.HasSchema = false
			} else {
				return nil, fmt.Errorf("vault: read drawing schema: %w", err)
			}
		} else {
			data.Schema = raw
		}
	}
	if snap.HasSVG {
		raw, err := os.ReadFile(filepath.Join(dir, "snapshot.svg"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				snap.HasSVG = false
			} else {
				return nil, fmt.Errorf("vault: read drawing svg: %w", err)
			}
		} else {
			data.SVG = raw
		}
	}
	if snap.HasPNG {
		raw, err := os.ReadFile(filepath.Join(dir, "snapshot.png"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				snap.HasPNG = false
			} else {
				return nil, fmt.Errorf("vault: read drawing png: %w", err)
			}
		} else {
			data.PNG = raw
		}
	}
	data.Snapshot = snap
	return data, nil
}

// ListDrawings returns cached drawing snapshot metadata ordered by drawing ID and version.
func (v *Vault) ListDrawings(ctx context.Context) ([]DrawingSnapshot, error) {
	_ = ctx
	v.mu.RLock()
	defer v.mu.RUnlock()
	root := filepath.Join(v.RuntimeDir(), "cache", "drawings")
	drawingDirs, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("vault: list drawings: %w", err)
	}
	var out []DrawingSnapshot
	for _, dd := range drawingDirs {
		if !dd.IsDir() || !IsValidDrawingID(dd.Name()) {
			continue
		}
		versionDirs, err := os.ReadDir(filepath.Join(root, dd.Name()))
		if err != nil {
			continue
		}
		for _, vd := range versionDirs {
			if !vd.IsDir() || !strings.HasPrefix(vd.Name(), "v") {
				continue
			}
			metaRaw, err := os.ReadFile(filepath.Join(root, dd.Name(), vd.Name(), "meta.json"))
			if err != nil {
				continue
			}
			var snap DrawingSnapshot
			if err := json.Unmarshal(metaRaw, &snap); err != nil {
				continue
			}
			out = append(out, snap)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DrawingID != out[j].DrawingID {
			return out[i].DrawingID < out[j].DrawingID
		}
		return out[i].Version < out[j].Version
	})
	return out, nil
}

func hasPNGMagic(data []byte) bool {
	magic := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	return len(data) >= len(magic) && string(data[:len(magic)]) == string(magic)
}
