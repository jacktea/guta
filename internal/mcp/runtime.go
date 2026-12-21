package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/jacktea/gota/internal/platform"
)

const (
	// RuntimeDescriptorFilename is the local runtime descriptor file that lets
	// external agents and `gota mcp` discover the running GUI endpoint/token.
	RuntimeDescriptorFilename = "mcp-runtime.json"
	// RuntimeTokenFilename stores the persistent random Bearer token locally.
	RuntimeTokenFilename = "mcp-token"

	// MCPPath is the single Streamable HTTP MCP endpoint path.
	MCPPath = "/mcp"
	// ProtocolVersion is the MCP protocol version implemented by this server.
	ProtocolVersion = "2025-03-26"
	// ServerName and ServerVersion identify this MCP implementation.
	ServerName    = "gota"
	ServerVersion = "0.1.0"
)

// RuntimeDescriptor is written to local application-support runtime state with
// mode 0600. It is never placed inside the synced Vault area.
type RuntimeDescriptor struct {
	Port      int       `json:"port"`
	URL       string    `json:"url"`
	Token     string    `json:"token"`
	PID       int       `json:"pid"`
	VaultRoot string    `json:"vault_root"`
	StartedAt time.Time `json:"started_at"`
}

// DefaultRuntimeDir returns the platform-specific local runtime directory.
func DefaultRuntimeDir() (string, error) {
	return platform.RuntimeDir()
}

// DescriptorPathForDir returns the descriptor path within runtimeDir.
func DescriptorPathForDir(runtimeDir string) string {
	return filepath.Join(runtimeDir, RuntimeDescriptorFilename)
}

// TokenPathForDir returns the token path within runtimeDir.
func TokenPathForDir(runtimeDir string) string {
	return filepath.Join(runtimeDir, RuntimeTokenFilename)
}

// LoadRuntimeDescriptor reads and minimally validates a runtime descriptor.
func LoadRuntimeDescriptor(path string) (RuntimeDescriptor, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return RuntimeDescriptor{}, err
	}
	var d RuntimeDescriptor
	if err := json.Unmarshal(raw, &d); err != nil {
		return RuntimeDescriptor{}, fmt.Errorf("mcp: parse runtime descriptor: %w", err)
	}
	if d.Port <= 0 || strings.TrimSpace(d.URL) == "" || strings.TrimSpace(d.Token) == "" {
		return RuntimeDescriptor{}, errors.New("mcp: runtime descriptor is incomplete")
	}
	return d, nil
}

// LoadRuntimeDescriptorFromDir reads the descriptor stored in runtimeDir.
func LoadRuntimeDescriptorFromDir(runtimeDir string) (RuntimeDescriptor, error) {
	return LoadRuntimeDescriptor(DescriptorPathForDir(runtimeDir))
}

// LoadOrCreateRuntimeToken persists a random 256-bit Bearer token in
// runtimeDir (mode 0600) and returns it. An existing valid token is reused so
// it stays stable across restarts.
func LoadOrCreateRuntimeToken(runtimeDir string) (string, error) {
	if strings.TrimSpace(runtimeDir) == "" {
		return "", errors.New("mcp: empty runtime directory")
	}
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return "", fmt.Errorf("mcp: create runtime dir: %w", err)
	}
	path := TokenPathForDir(runtimeDir)
	if raw, err := os.ReadFile(path); err == nil {
		token := strings.TrimSpace(string(raw))
		if isValidToken(token) {
			_ = os.Chmod(path, 0o600)
			return token, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("mcp: read token: %w", err)
	}
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("mcp: generate token: %w", err)
	}
	token := hex.EncodeToString(buf[:])
	if err := writeFileAtomic0600(runtimeDir, path, []byte(token)); err != nil {
		return "", err
	}
	return token, nil
}

func writeRuntimeToken(runtimeDir, path, token string) error {
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return fmt.Errorf("mcp: create runtime dir: %w", err)
	}
	return writeFileAtomic0600(runtimeDir, path, []byte(token))
}

func isValidToken(token string) bool {
	if len(token) != 64 {
		return false
	}
	for _, r := range token {
		if !unicode.Is(unicode.ASCII_Hex_Digit, r) {
			return false
		}
	}
	return true
}

func writeRuntimeDescriptor(runtimeDir, path string, d RuntimeDescriptor) error {
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return fmt.Errorf("mcp: create runtime dir: %w", err)
	}
	raw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return fmt.Errorf("mcp: encode runtime descriptor: %w", err)
	}
	return writeFileAtomic0600(runtimeDir, path, raw)
}

func writeFileAtomic0600(dir, target string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mcp-*.tmp")
	if err != nil {
		return fmt.Errorf("mcp: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("mcp: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("mcp: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("mcp: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("mcp: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		cleanup()
		return fmt.Errorf("mcp: install file: %w", err)
	}
	if err := os.Chmod(target, 0o600); err != nil {
		return fmt.Errorf("mcp: chmod file: %w", err)
	}
	return nil
}
