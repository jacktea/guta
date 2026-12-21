package platform

import (
	"os"
	"path/filepath"
	"strings"
)

// AppSupportDir returns the per-user application support directory for Gota.
// This directory is local to the machine and must never be placed inside a
// synced Vault directory. GOTA_APP_SUPPORT_DIR overrides it for tests and
// isolated launches.
func AppSupportDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("GOTA_APP_SUPPORT_DIR")); override != "" {
		return override, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "gota"), nil
}

// RuntimeDir returns the per-user local runtime directory used for ephemeral
// process state such as the MCP runtime descriptor and local access token.
// GOTA_RUNTIME_DIR overrides it for tests and isolated launches.
func RuntimeDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("GOTA_RUNTIME_DIR")); override != "" {
		return override, nil
	}
	base, err := AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "runtime"), nil
}
