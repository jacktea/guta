package vault_test

import (
	"os/exec"
	"strings"
	"testing"

	_ "github.com/jacktea/guta/internal/vault/adapters/kdoc"
)

func TestVaultCoreHasNoKDocDependency(t *testing.T) {
	cmd := exec.Command("go", "list", "-f", "{{.Imports}}", ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list ./internal/vault failed: %v\n%s", err, string(out))
	}
	for _, forbidden := range []string{
		"github.com/jacktea/kdoc/kdoc",
		"github.com/jacktea/DocFabric",
	} {
		if strings.Contains(string(out), forbidden) {
			t.Fatalf("internal/vault core package must not import %s; imports: %s", forbidden, strings.TrimSpace(string(out)))
		}
	}
}
