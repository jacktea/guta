package sitepublish

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected %s to exist: %v", path, err)
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to not exist, stat err=%v", path, err)
	}
}

func TestSiteWriterCreatesNewDirWritesNoJekyllAndManifest(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "nested", "site")
	genAt := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)

	w, err := OpenSiteWriter(outDir, WriteOptions{
		VaultID:     "vault_123",
		GeneratedAt: genAt,
	})
	if err != nil {
		t.Fatalf("OpenSiteWriter failed: %v", err)
	}
	if err := w.WriteFile("index.html", []byte("<html>ok</html>")); err != nil {
		t.Fatalf("WriteFile index.html failed: %v", err)
	}
	if err := w.WriteStream("data/site.json", bytes.NewReader([]byte(`{"ok":true}`))); err != nil {
		t.Fatalf("WriteStream data/site.json failed: %v", err)
	}
	res, err := w.Commit()
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	mustExist(t, filepath.Join(outDir, "index.html"))
	mustExist(t, filepath.Join(outDir, "data", "site.json"))
	mustExist(t, filepath.Join(outDir, NoJekyllFilename))
	mustExist(t, filepath.Join(outDir, ManifestFilename))

	wantFiles := []string{".nojekyll", "data/site.json", "index.html"}
	if !reflect.DeepEqual(res.Manifest.Files, wantFiles) {
		t.Fatalf("manifest files = %v, want %v", res.Manifest.Files, wantFiles)
	}
	if res.Manifest.SchemaVersion != ManifestSchemaVersion || res.Manifest.VaultID != "vault_123" || !res.Manifest.GeneratedAt.Equal(genAt) {
		t.Fatalf("unexpected manifest metadata: %+v", res.Manifest)
	}
	if res.TotalBytes != int64(len("<html>ok</html>")+len(`{"ok":true}`)) {
		t.Fatalf("TotalBytes = %d, unexpected", res.TotalBytes)
	}

	diskManifest, err := ReadManifest(outDir)
	if err != nil {
		t.Fatalf("ReadManifest failed: %v", err)
	}
	if !reflect.DeepEqual(diskManifest.Files, wantFiles) {
		t.Fatalf("disk manifest files = %v, want %v", diskManifest.Files, wantFiles)
	}
}

func TestSiteWriterIncrementalCleanupPreservesUserFiles(t *testing.T) {
	outDir := t.TempDir()

	// Seed user-owned files.
	gitDir := filepath.Join(outDir, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "CNAME"), []byte("docs.example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "robots.txt"), []byte("User-agent: *\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Simulate first publish into an already-managed directory (seed manifest first, or use Force for initial publish).
	res1, err := WriteSiteFiles(outDir, map[string][]byte{
		"index.html":              []byte("v1"),
		"data/docs/old.json":      []byte("old-doc"),
		"pdfjs/cmaps/stale.bcmap": []byte("stale-cmap"),
		"assets/keep.png":         []byte("keep"),
	}, WriteOptions{Force: true, VaultID: "v1"})
	if err != nil {
		t.Fatalf("first publish failed: %v", err)
	}
	if len(res1.RemovedFiles) != 0 {
		t.Fatalf("first publish removed files = %v, want none", res1.RemovedFiles)
	}

	// Second publish removes old doc and pdfjs tree, keeps assets/keep.png, adds new doc.
	res2, err := WriteSiteFiles(outDir, map[string][]byte{
		"index.html":         []byte("v2"),
		"data/docs/new.json": []byte("new-doc"),
		"assets/keep.png":    []byte("keep"),
	}, WriteOptions{Force: false, VaultID: "v1"})
	if err != nil {
		t.Fatalf("second publish failed: %v", err)
	}

	wantRemoved := []string{"data/docs/old.json", "pdfjs/cmaps/stale.bcmap"}
	if !reflect.DeepEqual(res2.RemovedFiles, wantRemoved) {
		t.Fatalf("RemovedFiles = %v, want %v", res2.RemovedFiles, wantRemoved)
	}
	mustNotExist(t, filepath.Join(outDir, "data", "docs", "old.json"))
	mustNotExist(t, filepath.Join(outDir, "pdfjs", "cmaps", "stale.bcmap"))
	mustNotExist(t, filepath.Join(outDir, "pdfjs", "cmaps"))
	mustNotExist(t, filepath.Join(outDir, "pdfjs"))

	// User-owned files and still-active files survive.
	mustExist(t, filepath.Join(outDir, ".git", "HEAD"))
	mustExist(t, filepath.Join(outDir, "CNAME"))
	mustExist(t, filepath.Join(outDir, "robots.txt"))
	mustExist(t, filepath.Join(outDir, "index.html"))
	mustExist(t, filepath.Join(outDir, "data", "docs", "new.json"))
	mustExist(t, filepath.Join(outDir, "assets", "keep.png"))
	mustExist(t, filepath.Join(outDir, NoJekyllFilename))
}

func TestSiteWriterRejectsNonEmptyUnmanagedDirUnlessForce(t *testing.T) {
	outDir := t.TempDir()
	stranger := filepath.Join(outDir, "existing.txt")
	if err := os.WriteFile(stranger, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := OpenSiteWriter(outDir, WriteOptions{Force: false, VaultID: "v1"})
	if !errors.Is(err, ErrNonEmptyTargetDir) {
		t.Fatalf("OpenSiteWriter(force=false) err = %v, want ErrNonEmptyTargetDir", err)
	}
	// Must not have created manifest or .nojekyll on refusal.
	mustNotExist(t, filepath.Join(outDir, ManifestFilename))
	mustNotExist(t, filepath.Join(outDir, NoJekyllFilename))
	mustExist(t, stranger)

	// Force=true writes managed files while leaving unmanaged files intact.
	if _, err := WriteSiteFiles(outDir, map[string][]byte{"index.html": []byte("site")}, WriteOptions{Force: true, VaultID: "v1"}); err != nil {
		t.Fatalf("WriteSiteFiles(force=true) failed: %v", err)
	}
	got, err := os.ReadFile(stranger)
	if err != nil || string(got) != "precious" {
		t.Fatalf("unmanaged file damaged: data=%q err=%v", string(got), err)
	}
	mustExist(t, filepath.Join(outDir, "index.html"))
	mustExist(t, filepath.Join(outDir, ManifestFilename))
}

func TestSiteWriterRejectsPathTraversalAndCorruptManifest(t *testing.T) {
	outDir := t.TempDir()
	w, err := OpenSiteWriter(outDir, WriteOptions{VaultID: "v1"})
	if err != nil {
		t.Fatalf("OpenSiteWriter failed: %v", err)
	}
	for _, bad := range []string{"", "../escape.txt", "/abs/path.txt", "a/../../b.txt", ".gota-site-manifest.json"} {
		if err := w.WriteFile(bad, []byte("x")); err == nil {
			t.Fatalf("expected error for invalid relative path %q", bad)
		}
	}

	// Corrupt manifest must return an error instead of silently deleting files.
	corruptDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(corruptDir, ManifestFilename), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSiteWriter(corruptDir, WriteOptions{Force: false}); err == nil {
		t.Fatalf("expected error for corrupt manifest")
	}

	// Target path is a regular file.
	fileTarget := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(fileTarget, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSiteWriter(fileTarget, WriteOptions{Force: true}); err == nil {
		t.Fatalf("expected error when target path is a regular file")
	}
}

func TestSiteWriterProtectsGitEvenIfTamperedInOldManifest(t *testing.T) {
	outDir := t.TempDir()
	gitHead := filepath.Join(outDir, ".git", "HEAD")
	if err := os.MkdirAll(filepath.Dir(gitHead), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gitHead, []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tampered := Manifest{
		SchemaVersion: ManifestSchemaVersion,
		VaultID:       "v1",
		Files:         []string{".git/HEAD", "old.html"},
	}
	raw, _ := json.Marshal(tampered)
	if err := os.WriteFile(filepath.Join(outDir, ManifestFilename), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "old.html"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := WriteSiteFiles(outDir, map[string][]byte{"index.html": []byte("new")}, WriteOptions{VaultID: "v1"})
	if err != nil {
		t.Fatalf("WriteSiteFiles failed: %v", err)
	}
	mustExist(t, gitHead)
	mustNotExist(t, filepath.Join(outDir, "old.html"))
	if !reflect.DeepEqual(res.RemovedFiles, []string{"old.html"}) {
		t.Fatalf("RemovedFiles = %v, want [old.html]", res.RemovedFiles)
	}
}
