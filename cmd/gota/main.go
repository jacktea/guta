package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/gota/frontend"
	gotaapp "github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/desktop"
	"github.com/jacktea/gota/internal/export"
	"github.com/jacktea/gota/internal/mcp"
	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/vault"
	"github.com/jacktea/gota/internal/websync"
)

func main() {
	spikeVerify := flag.Bool("spike-verify", false, "run live macOS desktop technical spikes and exit")
	flag.Parse()

	app := mygo.App
	app.SetName("Gota")

	assetStore, sampleAsset := desktop.NewMemoryAssetStore()
	shellState := desktop.NewShellState(nil)
	shellState.AISidebarOpen.Set(true)
	// Production credentials live in the macOS Keychain (in-memory off macOS).
	shellState.SetSecretStore(secretstore.PlatformStore("Gota"))
	defer shellState.StopSync()
	assetResolver := desktop.NewChainAssetResolver(
		desktop.NewVaultAssetResolver(func() *vault.Vault { return shellState.App().ActiveVault() }),
		assetStore.Resolve,
	)
	drawingResolver := desktop.NewVaultDrawingResolver(func() *vault.Vault { return shellState.App().ActiveVault() })
	if err := mygo.Protocol.Handle("mygo", desktop.NewProtocolHandler(frontend.DistFS(), assetResolver, drawingResolver)); err != nil {
		log.Fatalf("register mygo protocol handler: %v", err)
	}

	offscreenMermaid := desktop.NewOffscreenMermaidRenderer()
	shellState.App().SetMermaidRenderer(offscreenMermaid)

	mygo.Bind(desktop.NewHostBridge(shellState, sampleAsset.SHA256))

	if mcpServer, err := mcp.NewServer(mcp.ServerOptions{App: shellState.App(), UI: shellState}); err != nil {
		log.Printf("initialize MCP server: %v", err)
	} else if err := mcpServer.Start(context.Background()); err != nil {
		log.Printf("start MCP server: %v", err)
	} else {
		defer func() {
			if err := mcpServer.Close(context.Background()); err != nil {
				log.Printf("stop MCP server: %v", err)
			}
		}()
		shellState.App().SubscribeVaultChanged(func(v *vault.Vault) {
			root := ""
			if v != nil {
				root = v.Root()
			}
			if err := mcpServer.SetVaultRoot(root); err != nil {
				log.Printf("update MCP runtime descriptor: %v", err)
			}
		})
	}

	exitCode := 0

	app.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "Gota",
			Width:     1120,
			Height:    760,
			MinWidth:  640,
			MinHeight: 480,
			Hidden:    *spikeVerify,
			Content:   ui.View(desktop.ShellView(shellState)),
		})

		wv, err := win.NewWebView(mygo.WebViewOptions{
			URL: "/?asset=" + sampleAsset.SHA256,
		})
		if err != nil {
			log.Fatalf("create main ui.WebView: %v", err)
		}
		shellState.WebView.Set(wv)
		shellState.SetEditorRuntime(desktop.NewPageEditorRuntime(func() *mygo.Page { return wv.Page() }))

		win.OnBlur(func() {
			go func() {
				if _, err := shellState.OnWindowBlur(context.Background()); err != nil {
					log.Printf("flush on window blur failed: %v", err)
				}
			}()
		})
		win.OnFocus(func() {
			go func() {
				if _, err := shellState.OnWindowFocus(context.Background()); err != nil && !errors.Is(err, websync.ErrNotConfigured) {
					log.Printf("pull on window focus failed: %v", err)
				}
			}()
		})
		go func() {
			if err := shellState.StartSync(context.Background()); err != nil && !errors.Is(err, gotaapp.ErrNoActiveVault) {
				log.Printf("start sync failed: %v", err)
			}
		}()
		var closing atomic.Bool
		win.OnClose(func(e *mygo.CloseEvent) {
			if closing.Load() || !shellState.HasOpenTabs() {
				return
			}
			e.PreventDefault()
			go func() {
				if _, err := shellState.FlushActive(context.Background()); err != nil {
					log.Printf("flush before close failed: %v", err)
					return
				}
				closing.Store(true)
				win.Close()
			}()
		})

		if *spikeVerify {
			go func() {
				if err := runLiveSpikes(wv, shellState, sampleAsset.SHA256); err != nil {
					log.Printf("SPIKE VERIFICATION FAILED: %v", err)
					exitCode = 1
				} else {
					fmt.Println("ALL 4 DESKTOP TECHNICAL SPIKES PASSED")
				}
				app.Quit()
			}()
		}
	})

	if err := app.Run(); err != nil {
		offscreenMermaid.Close()
		log.Fatal(err)
	}
	offscreenMermaid.Close()
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

func runLiveSpikes(wv *mygo.WebView, st *desktop.ShellState, sampleSHA string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	page := wv.Page()
	if err := verifyEditorAndAssetSpike(page, sampleSHA); err != nil {
		return err
	}
	if err := verifyShortcutRoutingSpike(ctx, page, st); err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "gota-spike-verify-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	if err := verifySQLiteWALSpike(ctx, tmpDir); err != nil {
		return err
	}
	if err := verifyMermaidOffscreenSpike(ctx); err != nil {
		return err
	}
	return verifyTypstMitexSpike(ctx, tmpDir)
}

func verifyEditorAndAssetSpike(page *mygo.Page, sampleSHA string) error {
	deadline := time.Now().Add(15 * time.Second)
	for {
		ready, err := mygo.EvalAs[bool](page, `
const img = document.querySelector(".ProseMirror img");
return Boolean(window.__gotaEditorReady && img && img.complete && img.naturalWidth > 0);
`)
		if err == nil && ready {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for KdocEditor + mygo://asset image load (last err=%v)", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	imgSrc, err := mygo.EvalAs[string](page, `return document.querySelector(".ProseMirror img")?.getAttribute("src") || "";`)
	if err != nil {
		return fmt.Errorf("query rendered image src: %w", err)
	}
	if wantSrc := "mygo://asset/" + sampleSHA; imgSrc != wantSrc {
		return fmt.Errorf("rendered image src = %q, want %q", imgSrc, wantSrc)
	}
	fmt.Printf("[PASS] Spike 1 & 2: ui.WebView loaded @docfabric/kdoc-editor-bundle and streamed %s\n", imgSrc)
	return nil
}

func verifyShortcutRoutingSpike(ctx context.Context, page *mygo.Page, st *desktop.ShellState) error {
	_, err := page.EvalContext(ctx, `
const pm = document.querySelector(".ProseMirror");
if (!pm) throw new Error("missing .ProseMirror");
pm.focus();
const fire = (key, shift = false) => {
  pm.dispatchEvent(new KeyboardEvent("keydown", {
    key,
    metaKey: true,
    shiftKey: shift,
    bubbles: true,
    cancelable: true,
  }));
};
fire("p");
fire("s");
fire("w");
fire("t");
fire("f", true);
fire("k");
await new Promise((r) => setTimeout(r, 80));
if (!document.body.textContent.includes("插入链接")) {
  throw new Error("Mod-k did not trigger editor link dialog");
}
return true;
`)
	if err != nil {
		return fmt.Errorf("shortcut routing eval failed: %w", err)
	}

	wantShortcuts := desktop.HostShortcutIDs()
	shortcutDeadline := time.Now().Add(3 * time.Second)
	for {
		got := st.HistorySnapshot()
		if len(got) == len(wantShortcuts) && allShortcutsPresent(got, wantShortcuts) {
			break
		}
		if time.Now().After(shortcutDeadline) {
			return fmt.Errorf("host shortcut history = %v, want %v", got, wantShortcuts)
		}
		time.Sleep(25 * time.Millisecond)
	}
	fmt.Printf("[PASS] Spike 1b: WebView Mod-k preserved in editor; host shortcuts %v routed to Go\n", wantShortcuts)
	return nil
}

func allShortcutsPresent(got, want []string) bool {
	for _, w := range want {
		if !slices.Contains(got, w) {
			return false
		}
	}
	return true
}

func verifySQLiteWALSpike(ctx context.Context, tmpDir string) error {
	db, err := vault.OpenIndexDB(ctx, filepath.Join(tmpDir, "index.db"))
	if err != nil {
		return fmt.Errorf("sqlite WAL spike: %w", err)
	}
	mode, err := db.JournalMode(ctx)
	_ = db.Close()
	if err != nil || mode != "wal" {
		return fmt.Errorf("sqlite journal_mode = %q, err = %v", mode, err)
	}
	fmt.Println("[PASS] Spike 3: ncruces/go-sqlite3 WAL initialized cleanly under CGO_ENABLED=0")
	return nil
}

func verifyMermaidOffscreenSpike(ctx context.Context) error {
	renderer := desktop.NewOffscreenMermaidRenderer()
	defer renderer.Close()

	pngBytes, err := renderer.RenderPNG(ctx, "flowchart TD\n  A[Gota Spike] --> B[Offscreen PNG]")
	if err != nil {
		return fmt.Errorf("offscreen mermaid PNG spike: %w", err)
	}
	if len(pngBytes) < 256 {
		return fmt.Errorf("offscreen mermaid PNG unexpectedly small: %d bytes", len(pngBytes))
	}
	fmt.Printf("[PASS] Spike 4a: Hidden offscreen WebView rendered Mermaid to PNG (%d bytes)\n", len(pngBytes))
	return nil
}

func verifyTypstMitexSpike(ctx context.Context, tmpDir string) error {
	typstStatus, err := export.ProbeTypstEnvironment(export.ProbeOptions{
		CacheDir: filepath.Join(tmpDir, "typst-cache"),
	})
	if err != nil {
		return fmt.Errorf("probe typst: %w", err)
	}
	if !typstStatus.Available {
		return fmt.Errorf("typst missing (%s)", typstStatus.Guidance)
	}
	pdfBytes, err := export.CompileFormulaPDF(ctx, typstStatus, `E = mc^2`)
	if err != nil || !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		return fmt.Errorf("typst formula PDF compile failed: %v", err)
	}
	fmt.Printf("[PASS] Spike 4b: Typst + embedded mitex compiled formula PDF (%d bytes)\n", len(pdfBytes))
	return nil
}
