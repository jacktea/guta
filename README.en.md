<p align="center">
  <img src="resources/logo.png" alt="Guta" width="420" />
</p>

<p align="center">
  <a href="README.md">简体中文</a> · <strong>English</strong>
</p>

# Guta

Guta (Chinese name 「谷塔」, inspired by *"humble as a valley, storing knowledge like a tower"*) is a pure-Go (`CGO_ENABLED=0`), local-first desktop knowledge base and rich-text editor built on [mygo](https://github.com/egoist/mygo), the `github.com/jacktea/kdoc` Go core package, and the `@jacktea/kdoc-*` frontend SDK, with packaged builds for macOS, Windows, and Linux.

## Key Features

- **Single-Vault Storage**: Uses the format-agnostic **Node Envelope** v3 (`{vault.json, nodes/, objects/}`, `schema_version: 3`). **Folders** and document nodes are stored uniformly in `nodes/<id>.json`, while all body **Payloads** and **Sidecar Objects** are stored as content-addressed **Objects** under `objects/<sha[:2]>/<sha>.<ext>`, with local tree management, node metadata, dual-layer hash verification, and cascading trash.
- **Desktop Editing Experience**: Single primary `ui.WebView` hosting multi-tab editing, auto-save, and flush-on-blur/close, with content-addressed images streamed via `mygo://asset/<sha256>`.
- **Search & Navigation**: SQLite WAL (`ncruces/go-sqlite3`) with mixed Chinese/English FTS5 full-text search, command palette, bidirectional/backlink navigation, and filesystem watching.
- **Offline Import & Export**: Imports `.md`/`.markdown`, `.docx`, and `.dfpkg`; exports to `docx`, `pdf`, `md`, `epub`, `zip`, and `dfpkg`. During GUI runtime, a hidden offscreen WebView renders Mermaid diagrams to PNG for PDF/DOCX embedding; math formulas are rendered via local `typst` and built-in `mitex`.
- **Static Site Publishing**: Exports an entire Vault or a selected subtree into a self-contained, read-only SPA static site driven by pure Go (supporting `kdoc`, `markdown`, `drawing`, PDF, and generic files), with subpath-safe relative URLs, offline client-side full-text search, broken-link sanitization, safe incremental overwrites (`.guta-site-manifest.json`), on-demand `pdfjs/` output (excluding `pdf_tools_bg.wasm`), a desktop "Publish Static Site" dialog, one-click local loopback preview, and the `guta publish` CLI subcommand.
- **WebDAV Incremental Sync & Conflict Resolution**: Syncs `{vault.json, nodes/, objects/}` (local derived state under `.vault/` is excluded), supporting incremental pull/push, full `kdoc`/`markdown` **Payload** pulls, **Lazy Object Fetch** for large assets, hot-reload protection, tiered conflict merging, and conservative safe **Object** GC.
- **Proposals & AI Collaboration**: Built-in AI sidebar (BYOK, supporting OpenAI-Compatible / Ollama and Anthropic Messages streaming) where edits are reviewed through a diff-based Proposal workflow.
- **MCP Integration**: Built-in local loopback Streamable HTTP server (`/mcp`) plus `guta mcp` stdio mode that automatically proxies to a running GUI or connects directly to the Vault in headless pure-Go mode.

## Prerequisites

- **Go `1.27.3`**: Pulls `github.com/jacktea/kdoc` directly via [go.mod](go.mod); for local co-development, create a git-ignored `go.work` at the repo root pointing to `../kdoc`.
- **Node.js & `pnpm`**: Required to build the offline frontend editor bundle (see [frontend/package.json](frontend/package.json)).
- **Optional: `typst`**: Used for PDF export and math compilation; auto-detected from `PATH`, `/opt/homebrew/bin/typst`, `/usr/local/bin/typst` (and `/usr/bin/typst` on Linux).

## Build & Run

The frontend bundle (`frontend/dist`) is embedded into the Go binary via `go:embed` (see [frontend/embed.go](frontend/embed.go)), so build the frontend first on initial setup or after frontend changes.

```bash
# 1. Build frontend assets (pass KDOC_LOCAL_DIR=../kdoc for local kdoc development)
cd frontend && pnpm install && pnpm build && cd ..

# 2. Build the pure-Go (no CGO) binary
CGO_ENABLED=0 go build -o ./bin/guta ./cmd/guta

# 3. Launch the desktop client
# Automatically opens the last active Vault and starts the local MCP Streamable HTTP server
./bin/guta

# 4. Optional: run the macOS desktop spike verification and exit
./bin/guta --spike-verify
```

## One-Command Packaging

`scripts/build.sh` runs the full pipeline — frontend build → MyGo CLI cross-platform compilation and packaging → checksums and build metadata:

```bash
./scripts/build.sh                                 # Host platform; macOS produces 谷塔.app & .dmg
./scripts/build.sh -p darwin/universal             # Intel + Apple Silicon universal bundle
./scripts/build.sh -p linux/amd64,windows/amd64    # Cross-package Linux / Windows release artifacts
./scripts/build.sh --version 0.0.1 --test --clean  # Custom version, run go vet + go test first, clean output
```

- **Default flow**: Runs `pnpm install` (offline-first, falling back to network) if `frontend/node_modules` is missing, then `pnpm build`; compiles with the MyGo CLI (`go tool mygo build`, configured in `mygo.json`, `CGO_ENABLED=0`) and embeds frontend assets into a single binary.
- **Versioning**: Derived from git tags/commits (the first release is `0.0.1`; `0.0.1-<commit>` when untagged, appending `-dirty` for dirty working trees) and written to platform version metadata and output filenames.
- **macOS packaging**: Produces `build/darwin-<arch>/谷塔.app` and `guta-<version>-<arch>.dmg`, generating the icon from `resources/icon.png` and ad-hoc signing; configure Developer ID signing and notarization in `mygo.json` for public distribution.
- **Windows packaging**: Produces `build/windows-<arch>/谷塔.exe` (GUI subsystem without a console window, with embedded icon, version info, and DPI manifest); install NSIS (`makensis`) to additionally generate the `guta-setup-<version>-<arch>.exe` installer. Requires WebView2 Runtime (normally present on Windows 10/11).
- **Linux packaging**: Produces `build/linux-<arch>/guta`, `guta.desktop`, icons, `.deb`, `.rpm`, `PKGBUILD`, `guta-<version>-linux-<arch>.tar.gz`, and `install.sh`; requires GTK 4.14+ and WebKitGTK 6.0 (e.g. Ubuntu 24.04+, recent Fedora/Arch).
- **Outputs & checksums**: Platform artifacts live under `build/<os>-<arch>/`, with `build/SHA256SUMS` and `build/build-info.txt`.
- **Common flags**: `--skip-frontend` (reuse existing `frontend/dist`), `--skip-install`, `--no-dmg`, `--no-installer`, `--out <dir>`; run `./scripts/build.sh --help` for full usage.

### GitHub Actions CI & Releases

`.github/workflows/ci.yml` runs checks and packages every platform on push / pull request:

- **Checks**: `go vet`, `go test`, and frontend `typecheck` / `test` / `build`.
- **macOS**: `darwin/universal` (Apple Silicon + Intel) `.app` and `.dmg`.
- **Windows**: NSIS installers (NSIS is installed in CI) and portable zips for `windows/amd64` and `windows/arm64`.
- **Linux**: `.deb`, `.rpm`, and `.tar.gz` for `linux/amd64` and `linux/arm64`.

Pushing a `v*` tag (e.g. `v0.0.1`) automatically creates a GitHub Release: `scripts/prepare-release.sh` collects the platform artifacts, generates `SHA256SUMS`, and combines them with [CHANGELOG.md](CHANGELOG.md) into a Chinese release page with a download table, installation notes, and release highlights.

## Testing & Checks

```bash
# Go unit tests (no CGO)
CGO_ENABLED=0 go test ./...

# Frontend typecheck and tests
cd frontend && pnpm typecheck && pnpm test
```

## Keyboard Shortcuts

The following host shortcuts are handled by the Go desktop shell, while all other editing shortcuts remain inside the editor (see [internal/desktop/shell.go](internal/desktop/shell.go)):

| Shortcut | Action |
| :--- | :--- |
| `Cmd+P` (`Mod-p`) | Open command palette |
| `Cmd+S` (`Mod-s`) | Save / flush active tab |
| `Cmd+W` (`Mod-w`) | Close active tab |
| `Cmd+T` (`Mod-t`) | New / open tab |
| `Cmd+Shift+F` (`Mod-Shift-f`) | Global search |

## Static Site Publishing (`guta publish`)

`guta publish` exports a Vault in pure-Go (no CGO) mode into a static site directory viewable read-only in any browser (all relative paths, compatible with GitHub Pages, Cloudflare Pages, Nginx, S3, and arbitrary subpath hosting):

```bash
# Publish an entire Vault (reads <VaultRoot>/.vault/publish_config.json by default)
./bin/guta publish --vault /path/to/vault --out ./site-dist

# Publish a subtree, exclude tags, and disable PDF annotation export
./bin/guta publish \
  --vault /path/to/vault \
  --out ./site-dist \
  --title "Team Docs" \
  --subtitle "Read-only knowledge base" \
  --locale en \
  --root-node <node-id> \
  --exclude-tag private,draft \
  --include-pdf-annotations=false

# Use an external config file, emit a JSON report, or start a local preview server
./bin/guta publish --config ./publish.json --out ./site-dist --json
./bin/guta publish --vault /path/to/vault --out ./site-dist --serve --port 8080 --open

# Pass --force if the target directory is non-empty and has no .guta-site-manifest.json
./bin/guta publish --vault /path/to/vault --out ./existing-dir --force
```

- **Vault resolution priority**: `--vault` → `GUTA_VAULT_PATH` → `active-vault.json`.
- **Config override priority**: CLI flags → `--config` file → `<VaultRoot>/.vault/publish_config.json` → defaults.
- **Common flags**: `--vault`, `--out`, `--config`, `--title`, `--subtitle`, `--locale` (`zh` / `en`), `--root-node`, `--home-node`, `--exclude-tag` (repeatable or comma-separated), `--include-pdf-annotations` (default `true`), `--force`, `--serve`, `--port` (default `0` for a random free port), `--open` (requires `--serve`), `--json`.
- **On-demand assets & safe overwrites**: Outputs `pdfjs/` only when at least one PDF is included; subsequent publishes clean up removed pages using `.guta-site-manifest.json` while preserving user files such as `.git` and `CNAME`.

## MCP Integration

Guta exposes a unified MCP tool registry (protocol version `2025-03-26`) over two transports:

### 1. Stdio Mode (Recommended for External Agents)

```bash
./guta mcp
```

- **Online proxy**: If the GUI is running, automatically detects `runtime/mcp-runtime.json` and proxies requests with the Bearer token to the local `/mcp` endpoint.
- **Offline headless**: If the GUI is not running, opens the Vault directly in pure Go (`GUTA_VAULT_PATH` → `active-vault.json` → `vault_root` from runtime descriptor). UI tools (`ui_open_doc`, `ui_open_diff`) return `ui_unavailable`, and PDF/DOCX exports containing Mermaid diagrams return `mermaid_degraded` with `mermaid_guidance`.

Example MCP client configuration:

```json
{
  "mcpServers": {
    "guta": {
      "command": "/path/to/guta",
      "args": ["mcp"]
    }
  }
}
```

### 2. Streamable HTTP Mode

When the GUI starts, it listens on local loopback `/mcp`. The URL, port, and Bearer token are written to `mcp-runtime.json` in the local runtime directory (permissions `0600`).

### Registered Tools (15)

| Category | Tool | Description |
| :--- | :--- | :--- |
| Search & Read | `vault_list_tree` | List the Vault directory tree |
| | `vault_search` | Mixed FTS5 full-text search |
| | `doc_get_links` | Query outbound links and backlinks |
| | `doc_read` | Read document content and block structure |
| Write & Transfer | `doc_create` | Create a new document |
| | `doc_update_meta` | Update document metadata |
| | `doc_patch_blocks` | Apply block-level patches/edits |
| | `doc_import` | Offline import of `.docx`, `.md`/`.markdown`, `.dfpkg` |
| | `doc_export` | Offline export to `docx`, `pdf`, `md`, `epub`, `zip`, `dfpkg` |
| Proposal Workflow | `proposal_list` | List pending/historical proposals |
| | `proposal_resolve` | Accept or reject a proposal |
| Sync | `sync_status` | Check WebDAV sync status |
| | `sync_trigger` | Manually trigger sync |
| Desktop UI | `ui_open_doc` | Open a document in the GUI |
| | `ui_open_diff` | Open the diff review view in the GUI |

## Built-in AI Sidebar (BYOK)

- Supports two protocols (see [internal/llm/settings.go](internal/llm/settings.go)):
  - `openai_compatible` (OpenAI-compatible APIs, local Ollama, etc.; default `https://api.openai.com/v1`)
  - `anthropic` (Anthropic Messages API; default `https://api.anthropic.com`)
- API keys are stored exclusively in the OS credential store (macOS Keychain / Windows Credential Manager / Linux Secret Service); `ai-settings.json` persists only the `secret_ref` identifier.

## Local Config, Secrets & Environment Variables

The following files live in the local Application Support directory (e.g., `~/Library/Application Support/guta` on macOS) and are **never written into the synced Vault**:

| File | Purpose |
| :--- | :--- |
| `active-vault.json` | Tracks the active Vault path for GUI launch and headless `guta mcp` |
| `runtime/mcp-runtime.json` | Running GUI's MCP HTTP port, URL, PID, token, and `vault_root` |
| `runtime/mcp-token` | Persisted 256-bit Bearer token (permissions `0600`) |
| `runtime/ai-settings.json` | Built-in AI sidebar provider list and `auto_apply` setting (no plaintext keys) |

WebDAV passwords and AI provider API keys are stored in the OS credential store (macOS Keychain / Windows Credential Manager / Linux Secret Service; Linux requires libsecret and an available Secret Service such as GNOME Keyring or KWallet).

Supported environment variables:

| Variable | Description |
| :--- | :--- |
| `GUTA_APP_SUPPORT_DIR` | Override the local Application Support directory |
| `GUTA_RUNTIME_DIR` | Override the runtime directory (default `<APP_SUPPORT_DIR>/runtime`) |
| `GUTA_VAULT_PATH` | Explicitly specify the Vault path in headless `guta mcp` mode |

## Directory Structure

```text
cmd/guta/                       Desktop app & `guta mcp` CLI entrypoints
frontend/                       React + Vite frontend shell & @jacktea/kdoc-* integration
internal/app/                   Core application services (import/export, static site publishing, sync, merge, Proposal, GC)
internal/sitepublish/           Static site publishing engine (config, planning, multi-format export, link sanitization, manifest, preview)
internal/desktop/               mygo desktop shell, WebView bridge, custom protocol, offscreen Mermaid & AI UI
internal/vault/                 Single-Vault storage (nodes/ & objects/), tree, trash, SQLite FTS5 index & watcher
internal/vault/adapters/kdoc/   KDoc validation, content extraction & embedded reference scanning adapter
internal/websync/               WebDAV sync engine, clock & conflict detection
internal/mcp/                   MCP protocol implementation (Streamable HTTP, stdio proxy/headless & tool registry)
internal/agent/                 Built-in AI Agent service & tool orchestration
internal/llm/                   OpenAI-Compatible / Anthropic streaming clients & local settings
internal/export/                Mermaid & Typst/mitex export pipeline
internal/secretstore/           OS keychain credential storage abstraction
internal/platform/              Cross-platform paths, active-vault & Typst/font environment detection
docs/                           Architecture, design & engineering specification documents
```

## Related Documentation

- [Domain Glossary](GLOSSARY.md)
- [Architecture & Design](docs/architecture-and-design.md)
- [Multi-Format Knowledge Base & Plugin Architecture](docs/multi-format-plugin-architecture.md)
- [ADR-0006: Format-Agnostic Nodes and Unified Content-Addressed Objects](docs/adr/0006-format-agnostic-nodes-and-objects.md)
- [DocFabric Refactoring Spec](docs/docfabric-refactoring-spec.md)
- [Agent Guidelines](AGENTS.md)
