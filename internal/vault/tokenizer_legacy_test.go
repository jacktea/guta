package vault

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// These tests live in the internal package because they must manipulate the
// local FTS5 schema and the registered tokenizer names directly. They guard the
// regression that broke existing vaults when the project was renamed from gota
// to guta: the FTS5 tokenizer name was renamed too, and every index database
// built before the rename then failed to open with
// "no such tokenizer: gota_mixed".

func TestMixedTokenizerNameIsIndependentOfProductName(t *testing.T) {
	t.Parallel()

	if strings.Contains(mixedTokenizerName, "gota") || strings.Contains(mixedTokenizerName, "guta") {
		t.Fatalf("mixedTokenizerName = %q must not embed the product name", mixedTokenizerName)
	}
	names := mixedTokenizerNames()
	if len(names) < 2 {
		t.Fatalf("mixedTokenizerNames() = %v, want the current name plus legacy aliases", names)
	}
	if names[0] != mixedTokenizerName {
		t.Fatalf("mixedTokenizerNames()[0] = %q, want %q", names[0], mixedTokenizerName)
	}
	if !slices.Contains(names, "gota_mixed") {
		t.Fatalf("mixedTokenizerNames() = %v, want legacy alias %q registered", names, "gota_mixed")
	}
}

func TestOpenVaultReusesIndexBuiltWithPreRenameTokenizer(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-legacy-tokenizer")
	indexPath := filepath.Join(root, RuntimeDirName, IndexDBFilename)

	v, err := CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	node, err := v.CreateNode(ctx, CreateNodeInput{Kind: NodeKindDocument, Title: "Legacy rename probe"})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if err := v.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Simulate an index database left behind by a build that only knew the
	// pre-rename tokenizer name.
	retokenizeIndexDB(t, indexPath, "gota_mixed")

	reopened, err := OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault with pre-rename tokenizer: %v", err)
	}
	searchResp, err := reopened.Search(ctx, SearchRequest{Query: "Legacy"})
	if err != nil {
		_ = reopened.Close()
		t.Fatalf("Search after reopen: %v", err)
	}
	found := false
	for _, hit := range searchResp.Results {
		if hit.DocID == node.ID {
			found = true
		}
	}
	if !found {
		_ = reopened.Close()
		t.Fatalf("Search results = %+v, want the document %s", searchResp.Results, node.ID)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close reopened vault: %v", err)
	}

	// The legacy tables must be reused as-is: only the alias kept them working.
	schema := ftsSchemaSQL(t, indexPath)
	if !strings.Contains(schema, "gota_mixed") {
		t.Fatalf("fts schema after reopen = %q, want the legacy tokenizer preserved", schema)
	}
}

func TestOpenVaultRepairsUnknownTokenizerWithoutDiscardingIndexRows(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "vault-unknown-tokenizer")
	indexPath := filepath.Join(root, RuntimeDirName, IndexDBFilename)

	v, err := CreateVault(ctx, root)
	if err != nil {
		t.Fatalf("CreateVault: %v", err)
	}
	node, err := v.CreateNode(ctx, CreateNodeInput{Kind: NodeKindDocument, Title: "Unknown tokenizer probe"})
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	remote := RemoteObjectState{
		SHA256:     "7db3a1c0d0e4d3a7b6f7c1d2e3f40516a7b8c9d0e1f2031425364758697a8b9c",
		Extension:  "pdf",
		MediaType:  "application/pdf",
		ByteSize:   4096,
		RemotePath: "objects/7d/7db3a1c0d0e4d3a7b6f7c1d2e3f40516a7b8c9d0e1f2031425364758697a8b9c.pdf",
		RecordedAt: time.Now().UTC(),
	}
	if err := v.RecordRemoteObjectState(ctx, remote); err != nil {
		t.Fatalf("RecordRemoteObjectState: %v", err)
	}
	if err := v.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// A tokenizer name neither the current build nor a legacy alias knows.
	retokenizeIndexDB(t, indexPath, "gota_mixed_v0")

	reopened, err := OpenVault(ctx, root)
	if err != nil {
		t.Fatalf("OpenVault with unknown tokenizer: %v", err)
	}

	searchResp, err := reopened.Search(ctx, SearchRequest{Query: "Unknown"})
	if err != nil {
		t.Fatalf("Search after repair: %v", err)
	}
	found := false
	for _, hit := range searchResp.Results {
		if hit.DocID == node.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("Search results = %+v, want the document %s", searchResp.Results, node.ID)
	}

	// Only the derived FTS tables are repaired: index rows that cannot be
	// re-derived from the node files (remote object bookkeeping) must survive.
	state, ok, err := reopened.IndexDB().GetRemoteObject(ctx, remote.SHA256)
	if err != nil {
		t.Fatalf("GetRemoteObject: %v", err)
	}
	if !ok || state.RemotePath != remote.RemotePath {
		_ = reopened.Close()
		t.Fatalf("remote object = %+v ok=%v, want %q preserved", state, ok, remote.RemotePath)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close repaired vault: %v", err)
	}

	// The stale FTS tables must have been recreated with the stable tokenizer.
	schema := ftsSchemaSQL(t, indexPath)
	if !strings.Contains(schema, mixedTokenizerName) || strings.Contains(schema, "gota_mixed_v0") {
		t.Fatalf("fts schema after repair = %q, want tokenizer %q", schema, mixedTokenizerName)
	}
}

// retokenizeIndexDB rewrites the local FTS5 tables of an existing index database
// so they reference the given tokenizer name, keeping the remaining index rows.
func retokenizeIndexDB(t *testing.T, dbPath, tokenizer string) {
	t.Helper()
	ctx := context.Background()
	db, err := openSQLiteDBWithTokenizers(ctx, dbPath, mixedTokenizerName, tokenizer)
	if err != nil {
		t.Fatalf("open index db for retokenize: %v", err)
	}
	defer func() { _ = db.Close() }()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS fts_docs`,
		`DROP TABLE IF EXISTS fts_blocks`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("drop fts table: %v", err)
		}
	}
	if _, err := db.ExecContext(ctx, indexSchemaWith(tokenizer)); err != nil {
		t.Fatalf("recreate fts tables with tokenizer %q: %v", tokenizer, err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close index db after retokenize: %v", err)
	}
}

// ftsSchemaSQL returns the stored schema of the fts_docs table.
func ftsSchemaSQL(t *testing.T, dbPath string) string {
	t.Helper()
	ctx := context.Background()
	db, err := openSQLiteDB(ctx, dbPath)
	if err != nil {
		t.Fatalf("open index db to inspect fts schema: %v", err)
	}
	defer func() { _ = db.Close() }()
	var schema string
	err = db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE name = 'fts_docs'`).Scan(&schema)
	if err == sql.ErrNoRows {
		return ""
	}
	if err != nil {
		t.Fatalf("query fts schema: %v", err)
	}
	return schema
}
