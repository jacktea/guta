package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/frontend"
	gutaapp "github.com/jacktea/guta/internal/app"
	"github.com/jacktea/guta/internal/desktop"
	"github.com/jacktea/guta/internal/export"
	"github.com/jacktea/guta/internal/mcp"
	"github.com/jacktea/guta/internal/platform"
	"github.com/jacktea/guta/internal/secretstore"
	"github.com/jacktea/guta/internal/vault"
	"github.com/jacktea/guta/internal/websync"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(mcp.RunCLI(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "publish" {
		os.Exit(runPublishCLI(os.Args[2:], os.Stdout, os.Stderr))
	}

	spikeVerify := flag.Bool("spike-verify", false, "run live macOS desktop technical spikes and exit")
	spikeDrawingBoard := flag.Bool("spike-drawing-board", false, "run live macOS WKWebView @drawing-board/designer + DedicatedWorker spike and exit")
	flag.Parse()

	app := mygo.App
	app.SetName("谷塔")

	assetStore, sampleAsset := desktop.NewMemoryAssetStore()
	shellState := desktop.NewShellState(nil)
	// Keep the right AI sidebar collapsed on startup so the editor owns the window width.
	shellState.AISidebarOpen.Set(false)
	// Production credentials live in the macOS Keychain (in-memory off macOS).
	shellState.SetSecretStore(secretstore.PlatformStore("Guta"))
	// Persist the active vault in local app support (never inside the synced vault)
	// so `guta mcp` headless mode opens the same vault when the GUI is not running.
	shellState.App().SetActiveVaultPersistence(func(root string) error {
		if root == "" {
			return platform.ClearActiveVaultPath()
		}
		return platform.SaveActiveVaultPath(root)
	})
	// Wire local-only appearance/theme preferences and multi-vault history.
	if themesDir, err := platform.CustomThemesDir(); err == nil {
		shellState.SetCustomThemesDir(themesDir)
	}
	if prefs, err := platform.LoadDesktopPreferences(); err == nil {
		shellState.ApplyDesktopPreferences(prefs)
	} else {
		log.Printf("load desktop preferences: %v", err)
	}
	shellState.SetPreferencesPersistence(platform.SaveDesktopPreferences)
	if reg, err := platform.LoadVaultRegistry(); err == nil {
		shellState.LoadVaultRegistry(reg)
	} else {
		log.Printf("load vault registry: %v", err)
	}
	shellState.SetVaultRegistryPersistence(platform.SaveVaultRegistry)

	offscreenPDF := desktop.NewOffscreenPDFTextExtractor()
	shellState.App().SetPDFPageExtractor(offscreenPDF)
	defer func() {
		_ = shellState.StopSitePreview(context.Background())
		shellState.StopSync()
	}()
	if !*spikeVerify && !*spikeDrawingBoard {
		if root, err := platform.LoadActiveVaultPath(); err == nil && root != "" {
			if _, err := shellState.OpenVault(context.Background(), root); err != nil {
				log.Printf("open persisted active vault %q: %v", root, err)
			}
		} else if err != nil && !errors.Is(err, platform.ErrNoActiveVault) {
			log.Printf("load active vault config: %v", err)
		}
	}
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

	var mcpServer *mcp.Server
	if srv, err := mcp.NewServer(mcp.ServerOptions{App: shellState.App(), UI: shellState}); err != nil {
		log.Printf("initialize MCP server: %v", err)
	} else if err := srv.Start(context.Background()); err != nil {
		log.Printf("start MCP server: %v", err)
	} else {
		mcpServer = srv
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
		// Use the 谷塔 mark for the Windows/Linux taskbar and window icon;
		// macOS gets its Dock icon from the bundled AppIcon.icns instead.
		if runtime.GOOS != "darwin" {
			if err := mygo.App.Dock.SetIcon(desktop.AppIconPNG()); err != nil {
				log.Printf("set app icon: %v", err)
			}
		}
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "谷塔",
			Width:           1200,
			Height:          780,
			MinWidth:        720,
			MinHeight:       480,
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			TitleBarHeight:  36,
			BackgroundColor: shellState.ActiveThemeBackground(),
			Hidden:          *spikeVerify || *spikeDrawingBoard,
			Content:         ui.View(desktop.ShellView(shellState)),
		})
		if err := win.SetIcon(desktop.AppIconPNG()); err != nil {
			log.Printf("set window icon: %v", err)
		}
		shellState.SetWindowBackgroundCallback(func(bg string) {
			if bg != "" {
				_ = win.SetBackgroundColor(bg)
			}
		})

		// Wire native OS directory/file pickers for vault selection and offline import/export.
		shellState.FolderPicker = func(title, defaultPath string) (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:            win,
				Title:             title,
				DefaultPath:       defaultPath,
				Directory:         true,
				CreateDirectories: true,
			})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		}
		shellState.FilePicker = func(title, defaultPath string, extensions []string) (string, error) {
			var filters []mygo.FileFilter
			if len(extensions) > 0 {
				filters = []mygo.FileFilter{{Name: "Supported Documents", Extensions: extensions}}
			}
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:      win,
				Title:       title,
				DefaultPath: defaultPath,
				Filters:     filters,
			})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		}
		shellState.SavePicker = func(title, defaultPath string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:            win,
				Title:             title,
				DefaultPath:       defaultPath,
				CreateDirectories: true,
			})
		}
		shellState.SavePickerWithFilter = func(title, defaultPath, filterName string, extensions []string) (string, error) {
			var filters []mygo.FileFilter
			if len(extensions) > 0 {
				filters = []mygo.FileFilter{{Name: filterName, Extensions: extensions}}
			}
			return mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:            win,
				Title:             title,
				DefaultPath:       defaultPath,
				Filters:           filters,
				CreateDirectories: true,
			})
		}

		wvURL := "/?asset=" + sampleAsset.SHA256
		if *spikeVerify {
			wvURL += "&spike=1"
		}
		if *spikeDrawingBoard {
			wvURL = "/drawing-board-spike.html"
		}
		wv, err := win.NewWebView(mygo.WebViewOptions{
			URL: wvURL,
		})
		if err != nil {
			log.Printf("create main ui.WebView: %v", err)
			exitCode = 1
			app.Quit()
			return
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
			if err := shellState.StartSync(context.Background()); err != nil && !errors.Is(err, gutaapp.ErrNoActiveVault) {
				log.Printf("start sync failed: %v", err)
			}
		}()
		var closing atomic.Bool
		win.OnClose(func(e *mygo.CloseEvent) {
			if closing.Load() || !shellState.HasOpenTabs() {
				_ = shellState.StopSitePreview(context.Background())
				return
			}
			e.PreventDefault()
			go func() {
				_ = shellState.StopSitePreview(context.Background())
				if _, err := shellState.FlushActive(context.Background()); err != nil {
					if !errors.Is(err, vault.ErrNodeDeleted) &&
						!errors.Is(err, vault.ErrNotFound) &&
						!errors.Is(err, gutaapp.ErrNoActiveVault) {
						log.Printf("flush before close failed: %v", err)
					} else {
						log.Printf("ignoring deleted/missing node during close: %v", err)
					}
				}
				closing.Store(true)
				win.Close()
			}()
		})

		if *spikeDrawingBoard {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
				defer cancel()
				report, err := desktop.RunDrawingBoardSpike(ctx, wv.Page())
				if report != nil {
					if encoded, marshalErr := json.MarshalIndent(report, "", "  "); marshalErr == nil {
						fmt.Printf("DRAWING_BOARD_SPIKE_RESULT:\n%s\n", encoded)
					}
					for _, worker := range report.Workers {
						fmt.Printf("[SPIKE] worker %s url=%s mime=%q state=%s firstMessage=%.1fms\n", worker.Name, worker.URL, worker.ContentType, worker.State, worker.FirstMessageAtMs)
					}
					for _, engine := range report.Engines {
						fmt.Printf("[SPIKE] engine %s status=%s resultEngine=%s duration=%.1fms\n", engine.Engine, engine.Status, engine.ResultEngineID, engine.DurationMs)
					}
					fmt.Printf("[SPIKE] timings moduleImport=%.1fms prepareSchema=%.1fms mount=%.1fms firstFrame=%.1fms toSvg=%.1fms svgToPngBlob=%.1fms total=%.1fms\n", report.ModuleImportMs, report.PrepareSchemaMs, report.MountMs, report.FirstFrameMs, report.ToSvgMs, report.PngMs, report.CompletedAt)
				}
				if err != nil {
					log.Printf("DRAWING BOARD SPIKE FAILED: %v", err)
					exitCode = 1
				} else {
					fmt.Printf("DRAWING BOARD WKWEBVIEW SPIKE PASSED: %d workers, svg=%d bytes, png=%d bytes\n", len(report.Workers), report.SvgLength, report.PngBytes)
				}
				app.Quit()
			}()
		} else if *spikeVerify {
			go func() {
				if err := runLiveSpikes(wv, shellState, sampleAsset.SHA256); err != nil {
					log.Printf("SPIKE VERIFICATION FAILED: %v", err)
					exitCode = 1
				} else {
					fmt.Println("ALL 6 DESKTOP TECHNICAL SPIKES PASSED")
				}
				app.Quit()
			}()
		}
	})

	runErr := app.Run()
	if mcpServer != nil {
		if err := mcpServer.Close(context.Background()); err != nil {
			log.Printf("stop MCP server: %v", err)
		}
	}
	offscreenMermaid.Close()
	offscreenPDF.Close()
	_ = shellState.StopSitePreview(context.Background())
	shellState.StopSync()
	if runErr != nil {
		log.Printf("desktop app exited with error: %v", runErr)
		os.Exit(1)
	}
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

func runLiveSpikes(wv *mygo.WebView, st *desktop.ShellState, sampleSHA string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	page := wv.Page()
	if err := verifyEditorAndAssetSpike(page, sampleSHA); err != nil {
		return err
	}
	if err := verifyShortcutRoutingSpike(ctx, page, st); err != nil {
		return err
	}
	if err := verifyPDFPluginSpike(ctx, page, st); err != nil {
		return err
	}
	if err := verifyPDFExtractionSpike(ctx, st); err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "guta-spike-verify-*")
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
return Boolean(window.__gutaEditorReady && img && img.complete && img.naturalWidth > 0);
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
	fmt.Printf("[PASS] Spike 1 & 2: ui.WebView loaded @jacktea/kdoc-editor and streamed %s\n", imgSrc)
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

	pngBytes, err := renderer.RenderPNG(ctx, "flowchart TD\n  A[Guta Spike] --> B[Offscreen PNG]")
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
