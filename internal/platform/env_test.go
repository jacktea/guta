package platform

import (
	"slices"
	"testing"
)

func TestFontDirsForOSDeduplicatesAndFiltersMissing(t *testing.T) {
	t.Parallel()

	existing := map[string]bool{
		"/System/Library/Fonts":          true,
		"/Users/alice/Library/Fonts":     true,
		"/usr/share/fonts":               true,
		"/home/alice/.local/share/fonts": true,
	}
	exists := func(p string) bool { return existing[p] }

	darwinDirs := fontDirsForOS("darwin", func() (string, error) { return "/Users/alice", nil }, func(string) string { return "" }, exists)
	wantDarwin := []string{"/System/Library/Fonts", "/Users/alice/Library/Fonts"}
	if !slices.Equal(darwinDirs, wantDarwin) {
		t.Fatalf("darwinDirs = %v, want %v", darwinDirs, wantDarwin)
	}

	linuxDirs := fontDirsForOS("linux", func() (string, error) { return "/home/alice", nil }, func(string) string { return "" }, exists)
	wantLinux := []string{"/usr/share/fonts", "/home/alice/.local/share/fonts"}
	if !slices.Equal(linuxDirs, wantLinux) {
		t.Fatalf("linuxDirs = %v, want %v", linuxDirs, wantLinux)
	}
}
