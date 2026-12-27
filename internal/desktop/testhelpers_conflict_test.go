package desktop_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync/webtest"
)

func desktopWebtestNew(t *testing.T) *webtest.Server {
	t.Helper()
	srv := webtest.New()
	t.Cleanup(srv.Close)
	return srv
}

func storeDesktopPng(t *testing.T, a *app.App, r uint8) (string, []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 3, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 3; x++ {
			img.SetRGBA(x, y, color.RGBA{R: r, G: 7, B: 9, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	data := buf.Bytes()
	rec, err := a.ActiveVault().StoreObject(context.Background(), "a.png", "image/png", data)
	if err != nil {
		t.Fatalf("StoreObject: %v", err)
	}
	return rec.SHA256, data
}

func readDesktopNodeKDoc(t *testing.T, v *vault.Vault, node *vault.Node) map[string]any {
	t.Helper()
	if v == nil || node == nil {
		return nil
	}
	k, err := v.ReadNodeKDoc(node)
	if err != nil {
		t.Fatalf("ReadNodeKDoc(%s): %v", node.ID, err)
	}
	return k
}
