package platform

import (
	"os"
	"path/filepath"
)

// AppSupportDir returns the per-user application support directory for Gota.
// This directory is local to the machine and must never be placed inside a
// synced Vault directory.
func AppSupportDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "gota"), nil
}

// RuntimeDir returns the per-user local runtime directory used for ephemeral
// process state such as the MCP runtime descriptor and local access token.
func RuntimeDir() (string, error) {
	base, err := AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "runtime"), nil
}
