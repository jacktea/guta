package vault_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jacktea/guta/internal/vault"
)

func TestOpenIndexDBEnablesWALAndPersistsReadWrite(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), ".vault", "index.db")

	db, err := vault.OpenIndexDB(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenIndexDB() failed: %v", err)
	}

	mode, err := db.JournalMode(ctx)
	if err != nil {
		t.Fatalf("JournalMode() failed: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want %q", mode, "wal")
	}

	if err := db.SetMeta(ctx, "spike_probe", "ok-wal-v1"); err != nil {
		t.Fatalf("SetMeta() failed: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}

	reopened, err := vault.OpenIndexDB(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen OpenIndexDB() failed: %v", err)
	}
	defer reopened.Close()

	got, ok, err := reopened.GetMeta(ctx, "spike_probe")
	if err != nil {
		t.Fatalf("GetMeta() failed: %v", err)
	}
	if !ok || got != "ok-wal-v1" {
		t.Fatalf("GetMeta() = (%q, %v), want (%q, true)", got, ok, "ok-wal-v1")
	}
}
