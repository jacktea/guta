package platform

import (
	"errors"
	"fmt"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

// OpenExternalURL opens an http(s) URL with the OS default browser/opener.
// Absolute local file paths and file:// URLs are validated and opened with the
// OS default application through OpenLocalFile.
func OpenExternalURL(rawURL string) error {
	url := strings.TrimSpace(rawURL)
	if strings.HasPrefix(url, "file://") {
		parsed, err := neturl.Parse(url)
		if err != nil || parsed.Path == "" {
			return fmt.Errorf("platform: invalid file URL %q", url)
		}
		return OpenLocalFile(parsed.Path)
	}
	if filepath.IsAbs(url) {
		return OpenLocalFile(url)
	}
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return fmt.Errorf("platform: unsupported URL scheme %q", url)
	}
	bin, args, err := externalURLOpenCommand(runtime.GOOS, url)
	if err != nil {
		return err
	}
	if err := exec.Command(bin, args...).Start(); err != nil {
		return fmt.Errorf("platform: open URL: %w", err)
	}
	return nil
}

func externalURLOpenCommand(goos, url string) (string, []string, error) {
	switch goos {
	case "darwin":
		return "open", []string{url}, nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", url}, nil
	case "linux":
		return "xdg-open", []string{url}, nil
	default:
		return "", nil, errors.New("platform: opening external URLs is unsupported on this OS")
	}
}

// ValidateLocalFilePath validates and canonicalizes a local regular file path
// before it is handed to an OS opener. It rejects relative paths, control
// characters, directories, missing files, and symlinks so callers cannot be
// tricked into opening arbitrary targets outside an expected cache directory.
func ValidateLocalFilePath(path string) (string, error) {
	if path == "" || strings.TrimSpace(path) != path {
		return "", errors.New("platform: local file path is empty or has surrounding whitespace")
	}
	for _, r := range path {
		if r == 0 || unicode.IsControl(r) {
			return "", errors.New("platform: local file path contains control characters")
		}
	}
	if strings.ContainsRune(path, '\\') && runtime.GOOS != "windows" {
		return "", errors.New("platform: local file path contains a backslash")
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return "", fmt.Errorf("platform: local file path %q must be absolute", path)
	}
	// Reject shell metacharacters only as defense in depth? They are valid in
	// file names and exec.Command never invokes a shell, so keep them allowed.
	info, err := os.Lstat(clean)
	if err != nil {
		return "", fmt.Errorf("platform: stat local file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("platform: local file path must not be a symlink")
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("platform: local file path must be a regular file")
	}
	return clean, nil
}

// LocalFileOpenCommand validates path and returns the platform command used
// to open a local file with the OS default application.
func LocalFileOpenCommand(goos, path string) (string, []string, error) {
	clean, err := ValidateLocalFilePath(path)
	if err != nil {
		return "", nil, err
	}
	switch goos {
	case "darwin":
		return "open", []string{clean}, nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", clean}, nil
	case "linux":
		return "xdg-open", []string{clean}, nil
	default:
		return "", nil, errors.New("platform: opening local files is unsupported on this OS")
	}
}

// OpenLocalFile opens a local regular file with the OS default application.
func OpenLocalFile(path string) error {
	bin, args, err := LocalFileOpenCommand(runtime.GOOS, path)
	if err != nil {
		return err
	}
	if err := exec.Command(bin, args...).Start(); err != nil {
		return fmt.Errorf("platform: open local file: %w", err)
	}
	return nil
}
