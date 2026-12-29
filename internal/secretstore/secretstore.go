// Package secretstore provides a small cross-platform credential storage
// abstraction. macOS uses the system Keychain via the `security` CLI; Windows
// and Linux use MyGo's native credential store (Windows Credential Manager and
// Linux Secret Service via libsecret); tests use an in-memory implementation.
package secretstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

// ErrNotFound is returned by Get when a key does not exist. Implementations may
// also return (value="", found=false, err=nil); callers should honor found.
var ErrNotFound = errors.New("secretstore: secret not found")

// ErrUnsupportedPlatform indicates KeychainStore was used off macOS.
var ErrUnsupportedPlatform = errors.New("secretstore: platform credential store unsupported")

// Store is the port over OS credential storage (Get/Set/Delete).
type Store interface {
	Get(ctx context.Context, key string) (string, bool, error)
	Set(ctx context.Context, key, value string) error
	Delete(ctx context.Context, key string) error
}

// MemoryStore is an in-memory Store for tests and fallback platforms.
type MemoryStore struct {
	mu     sync.RWMutex
	values map[string]string
}

// NewMemoryStore creates an empty in-memory secret store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{values: make(map[string]string)}
}

// Get retrieves a secret value.
func (m *MemoryStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	value, ok := m.values[key]
	return value, ok, nil
}

// Set stores a secret value.
func (m *MemoryStore) Set(_ context.Context, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = make(map[string]string)
	}
	m.values[key] = value
	return nil
}

// Delete removes a secret value.
func (m *MemoryStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, key)
	return nil
}

// CommandRunner abstracts executing the macOS `security` binary for tests.
type CommandRunner func(ctx context.Context, name string, args ...string) (stdout []byte, exitCode int, err error)

// KeychainStore stores secrets as generic passwords in the macOS Keychain using
// the standard `security` command line tool. It never writes secrets to config
// files.
type KeychainStore struct {
	service string
	goos    string
	run     CommandRunner
}

// NewKeychainStore creates a Keychain-backed store for the given service name.
func NewKeychainStore(service string) *KeychainStore {
	service = strings.TrimSpace(service)
	if service == "" {
		service = "Guta"
	}
	return &KeychainStore{
		service: service,
		goos:    runtime.GOOS,
		run:     execSecurity,
	}
}

// NewKeychainStoreWithRunner is intended for tests that simulate the security CLI.
func NewKeychainStoreWithRunner(service, goos string, runner CommandRunner) *KeychainStore {
	if service == "" {
		service = "Guta"
	}
	if runner == nil {
		runner = execSecurity
	}
	return &KeychainStore{service: service, goos: goos, run: runner}
}

func execSecurity(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.Bytes(), exitErr.ExitCode(), fmt.Errorf("secretstore: %s %s: %s", name, strings.Join(redactArgs(args), " "), strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), -1, err
}

func redactArgs(args []string) []string {
	out := append([]string(nil), args...)
	for i := 0; i < len(out)-1; i++ {
		if out[i] == "-w" && i > 0 {
			out[i+1] = "***"
		}
	}
	return out
}

// Get reads a generic password from the Keychain.
func (k *KeychainStore) Get(ctx context.Context, key string) (string, bool, error) {
	if k == nil {
		return "", false, errors.New("secretstore: nil keychain store")
	}
	if k.goos != "" && k.goos != "darwin" {
		return "", false, ErrUnsupportedPlatform
	}
	stdout, code, err := k.run(ctx, "security", "find-generic-password", "-s", k.service, "-a", key, "-w")
	if code == 44 {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimRight(string(stdout), "\r\n"), true, nil
}

// Set writes or updates a generic password in the Keychain.
func (k *KeychainStore) Set(ctx context.Context, key, value string) error {
	if k == nil {
		return errors.New("secretstore: nil keychain store")
	}
	if k.goos != "" && k.goos != "darwin" {
		return ErrUnsupportedPlatform
	}
	_, _, err := k.run(ctx, "security", "add-generic-password", "-U", "-s", k.service, "-a", key, "-w", value)
	return err
}

// Delete removes a generic password from the Keychain. A missing item is not an error.
func (k *KeychainStore) Delete(ctx context.Context, key string) error {
	if k == nil {
		return errors.New("secretstore: nil keychain store")
	}
	if k.goos != "" && k.goos != "darwin" {
		return ErrUnsupportedPlatform
	}
	_, code, err := k.run(ctx, "security", "delete-generic-password", "-s", k.service, "-a", key)
	if code == 44 {
		return nil
	}
	return err
}

// PlatformStore returns KeychainStore on macOS and MemoryStore elsewhere. On
// macOS callers that need deterministic tests should inject MemoryStore.
// mygoStore adapts MyGo's Secrets module (Windows Credential Manager on
// Windows, Secret Service via libsecret on Linux) to Store.
type mygoStore struct {
	service string
}

func (s mygoStore) module() mygo.SecretsModule {
	return mygo.Secrets.Service(s.service)
}

func (s mygoStore) Get(ctx context.Context, key string) (string, bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
	}
	value, err := s.module().Get(key)
	if err != nil {
		if errors.Is(err, mygo.ErrSecretNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(value), true, nil
}

func (s mygoStore) Set(ctx context.Context, key, value string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return s.module().Set(key, []byte(value))
}

func (s mygoStore) Delete(ctx context.Context, key string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	err := s.module().Delete(key)
	if err != nil && errors.Is(err, mygo.ErrSecretNotFound) {
		return nil
	}
	return err
}

// PlatformStore returns the persistent OS credential store for the current
// platform. macOS keeps using the existing `security` CLI Keychain store so
// previously saved credentials remain readable; Windows and Linux use MyGo's
// native credential store (Credential Manager / Secret Service via libsecret).
func PlatformStore(service string) Store {
	service = strings.TrimSpace(service)
	if service == "" {
		service = "Guta"
	}
	if runtime.GOOS == "darwin" {
		return NewKeychainStore(service)
	}
	return mygoStore{service: service}
}
