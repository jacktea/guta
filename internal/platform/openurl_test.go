package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateLocalFilePath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "notes with spaces.md")
	if err := os.WriteFile(file, []byte("# hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ValidateLocalFilePath(file)
	if err != nil {
		t.Fatalf("ValidateLocalFilePath(valid) error: %v", err)
	}
	if got != file {
		t.Fatalf("ValidateLocalFilePath = %q, want %q", got, file)
	}

	// Symlinks are rejected to prevent external-edit copy redirection.
	link := filepath.Join(dir, "link.md")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateLocalFilePath(link); err == nil {
		t.Fatalf("ValidateLocalFilePath(symlink) succeeded, want error")
	}
	// Directories, relative paths, missing files, and control characters fail.
	for _, bad := range []string{
		"",
		"relative/path.md",
		dir,
		filepath.Join(dir, "missing.md"),
		file + "\n",
		file + "\x00",
		"  " + file + "  ",
	} {
		if _, err := ValidateLocalFilePath(bad); err == nil {
			t.Fatalf("ValidateLocalFilePath(%q) succeeded, want error", bad)
		}
	}
}

func TestLocalFileOpenCommandCrossPlatform(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "doc;$(rm -rf).pdf")
	if err := os.WriteFile(file, []byte("%PDF-1.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		goos string
		bin  string
	}{
		{"darwin", "open"},
		{"linux", "xdg-open"},
		{"windows", "rundll32"},
	}
	for _, tc := range cases {
		bin, args, err := LocalFileOpenCommand(tc.goos, file)
		if err != nil {
			t.Fatalf("LocalFileOpenCommand(%s): %v", tc.goos, err)
		}
		if bin != tc.bin {
			t.Fatalf("LocalFileOpenCommand(%s) bin = %q, want %q", tc.goos, bin, tc.bin)
		}
		foundFile := false
		for _, arg := range args {
			if arg == file {
				foundFile = true
			}
			if strings.Contains(arg, "sh -c") {
				t.Fatalf("unexpected shell in args: %v", args)
			}
		}
		if !foundFile {
			t.Fatalf("LocalFileOpenCommand(%s) args = %v, want path arg %q", tc.goos, args, file)
		}
	}
	if _, _, err := LocalFileOpenCommand("plan9", file); err == nil {
		t.Fatal("LocalFileOpenCommand(plan9) succeeded, want error")
	}
	// Path validation also applies while constructing the open command.
	if _, _, err := LocalFileOpenCommand("darwin", "relative.txt"); err == nil {
		t.Fatal("LocalFileOpenCommand(relative) succeeded, want error")
	}
}

func TestOpenLocalFileRejectsUnsafePathsWithoutExecuting(t *testing.T) {
	t.Parallel()
	if err := OpenLocalFile("-a"); err == nil {
		t.Fatal("OpenLocalFile(-a) succeeded, want error")
	}
	if err := OpenLocalFile("relative/path.pdf"); err == nil {
		t.Fatal("OpenLocalFile(relative) succeeded, want error")
	}
}
