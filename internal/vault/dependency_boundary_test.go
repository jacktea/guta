package vault_test

import (
	"os/exec"
	"strings"
	"testing"

	_ "github.com/jacktea/gota/internal/vault/adapters/kdoc"
)

func TestVaultCoreHasNoKDocDependency(t *testing.T) {
	cmd := exec.Command("go", "list", "-f", "{{.Imports}}", ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list ./internal/vault failed: %v\n%s", err, string(out))
	}
	const forbidden = "github.com/jacktea/DocFabric/pkg/kdoc"
	if strings.Contains(string(out), forbidden) {
		t.Fatalf("internal/vault core package must not import %s; imports: %s", forbidden, strings.TrimSpace(string(out)))
	}
}
