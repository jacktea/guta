package platform

import (
	"os"
	"path/filepath"
	"runtime"
)

// DefaultTypstFontDirs returns standard OS font directories that exist on disk.
func DefaultTypstFontDirs() []string {
	return fontDirsForOS(runtime.GOOS, os.UserHomeDir, os.Getenv, dirExists)
}

func fontDirsForOS(
	goos string,
	userHome func() (string, error),
	getenv func(string) string,
	exists func(string) bool,
) []string {
	var candidates []string
	home, _ := userHome()

	switch goos {
	case "darwin":
		candidates = []string{
			"/System/Library/Fonts",
			"/Library/Fonts",
		}
		if home != "" {
			candidates = append(candidates, filepath.Join(home, "Library", "Fonts"))
		}
	case "linux":
		candidates = []string{
			"/usr/share/fonts",
			"/usr/local/share/fonts",
		}
		if xdg := getenv("XDG_DATA_HOME"); xdg != "" {
			candidates = append(candidates, filepath.Join(xdg, "fonts"))
		} else if home != "" {
			candidates = append(candidates, filepath.Join(home, ".local", "share", "fonts"))
		}
	case "windows":
		if winDir := getenv("WINDIR"); winDir != "" {
			candidates = append(candidates, filepath.Join(winDir, "Fonts"))
		} else {
			candidates = append(candidates, `C:\Windows\Fonts`)
		}
		if localAppData := getenv("LOCALAPPDATA"); localAppData != "" {
			candidates = append(candidates, filepath.Join(localAppData, "Microsoft", "Windows", "Fonts"))
		}
	}

	seen := make(map[string]struct{}, len(candidates))
	var out []string
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if _, ok := seen[dir]; ok {
			continue
		}
		seen[dir] = struct{}{}
		if exists(dir) {
			out = append(out, dir)
		}
	}
	return out
}

// DefaultTypstBinaryCandidates returns candidate paths to probe for typst in
// addition to PATH lookup.
func DefaultTypstBinaryCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"typst",
			"/opt/homebrew/bin/typst",
			"/usr/local/bin/typst",
		}
	case "linux":
		return []string{
			"typst",
			"/usr/local/bin/typst",
			"/usr/bin/typst",
		}
	default:
		return []string{"typst"}
	}
}

// AppCacheDir returns the OS-standard cache directory for Gota.
func AppCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "gota"), nil
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
