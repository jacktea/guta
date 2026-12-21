package desktop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"sync"
	"time"
)

// SampleAsset holds a deterministic in-memory PNG asset for protocol spike validation.
type SampleAsset struct {
	SHA256    string
	MediaType string
	Data      []byte
	ModTime   time.Time
}

// MemoryAssetStore provides a thread-safe SHA-256 asset resolver for spikes and tests.
type MemoryAssetStore struct {
	mu     sync.RWMutex
	assets map[string]SampleAsset
}

// NewMemoryAssetStore creates an asset store seeded with a deterministic test PNG.
func NewMemoryAssetStore() (*MemoryAssetStore, SampleAsset) {
	pngBytes := buildSamplePNG()
	sha := SumSHA256Hex(pngBytes)
	sample := SampleAsset{
		SHA256:    sha,
		MediaType: "image/png",
		Data:      pngBytes,
		ModTime:   time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC),
	}
	return &MemoryAssetStore{
		assets: map[string]SampleAsset{
			sha: sample,
		},
	}, sample
}

// Resolve implements AssetResolver for mygo://asset/<sha256>.
func (s *MemoryAssetStore) Resolve(_ context.Context, sha256Hex string) (*AssetStream, error) {
	s.mu.RLock()
	asset, ok := s.assets[sha256Hex]
	s.mu.RUnlock()
	if !ok {
		return nil, os.ErrNotExist
	}
	return &AssetStream{
		MediaType: asset.MediaType,
		Reader:    bytes.NewReader(asset.Data),
		Size:      int64(len(asset.Data)),
		ModTime:   asset.ModTime,
	}, nil
}

func buildSamplePNG() []byte {
	const size = 96
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			c := color.RGBA{R: 37, G: 99, B: 235, A: 255}
			if (x/12+y/12)%2 == 0 {
				c = color.RGBA{R: 16, G: 185, B: 129, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
