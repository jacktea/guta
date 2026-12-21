package platform

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// OpenExternalURL opens an http(s) URL with the OS default browser/opener.
func OpenExternalURL(rawURL string) error {
	url := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return fmt.Errorf("platform: unsupported URL scheme %q", url)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	default:
		return errors.New("platform: opening external URLs is unsupported on this OS")
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("platform: open URL: %w", err)
	}
	return nil
}
