package desktop

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestUITextsBilingualNonEmptyAlignment(t *testing.T) {
	checkTable := func(name string, tbl UITexts) {
		t.Helper()
		v := reflect.ValueOf(tbl)
		typ := v.Type()
		for i := 0; i < v.NumField(); i++ {
			f := typ.Field(i)
			if f.Type.Kind() != reflect.String {
				continue
			}
			val := strings.TrimSpace(v.Field(i).String())
			if val == "" {
				t.Errorf("%s.%s is empty", name, f.Name)
			}
		}
	}

	checkTable("zhCNTexts", zhCNTexts)
	checkTable("enUSTexts", enUSTexts)

	// Explicitly verify key publish strings differ/exist across locales.
	if zhCNTexts.PublishRibbonTooltip == "" || enUSTexts.PublishRibbonTooltip == "" {
		t.Fatal("publish ribbon tooltip missing")
	}
	if zhCNTexts.PublishMenuItem == "" || enUSTexts.PublishMenuItem == "" {
		t.Fatal("publish menu item missing")
	}
	if zhCNTexts.PublishDialogTitle == "" || enUSTexts.PublishDialogTitle == "" {
		t.Fatal("publish dialog title missing")
	}
}

func TestOpenLocalDirCommandCrossPlatform(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		goos string
		bin  string
	}{
		{"darwin", "open"},
		{"linux", "xdg-open"},
		{"windows", "explorer"},
	}
	for _, tc := range cases {
		bin, args, err := openLocalDirCommand(tc.goos, dir)
		if err != nil {
			t.Fatalf("openLocalDirCommand(%s): %v", tc.goos, err)
		}
		if bin != tc.bin || len(args) != 1 || args[0] != dir {
			t.Fatalf("openLocalDirCommand(%s) = (%q, %v), want (%q, [%q])", tc.goos, bin, args, tc.bin, dir)
		}
	}
	if _, _, err := openLocalDirCommand("darwin", "relative/dir"); err == nil {
		t.Fatal("expected error for relative dir")
	}
	if _, _, err := openLocalDirCommand("darwin", file); err == nil {
		t.Fatal("expected error for regular file")
	}
}
