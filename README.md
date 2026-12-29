<p align="center">
  <img src="resources/logo-zh.png" alt="谷塔（Guta）" width="420" />
</p>

<p align="center">
  <strong>简体中文</strong> · <a href="README.en.md">English</a>
</p>

# Guta（谷塔）

Guta（中文名「谷塔」，取「虚怀若谷、藏识如塔」之意）是一款纯 Go（`CGO_ENABLED=0`）的本地优先桌面知识库与富文本编辑器客户端，基于 [mygo](https://github.com/egoist/mygo)、`github.com/jacktea/kdoc` Go 核心包以及 `@jacktea/kdoc-*` 前端 SDK 构建，支持 macOS、Windows 与 Linux 多平台打包发布。

## 核心特性

- **单 Vault 管理**：采用格式无关的 **Node Envelope** v3（`{vault.json, nodes/, objects/}`，`schema_version: 3`），**Folder** 与文档节点统一存储于 `nodes/<id>.json`，所有正文 **Payload** 与 **Sidecar Object** 统一以内容寻址 **Object** 存储于 `objects/<sha[:2]>/<sha>.<ext>`；支持本地目录树、节点元信息、双层哈希校验与级联回收站。
- **桌面编辑体验**：单主 `ui.WebView` 复用多标签页编辑、自动保存与窗口失焦/关闭前刷盘，内容寻址图片资源通过 `mygo://asset/<sha256>` 流式加载。
- **检索与导航**：SQLite WAL（`ncruces/go-sqlite3`）+ 中英文混合 FTS5 全文搜索、命令面板与文档双向/反向链接，带文件系统监听。
- **离线导入导出**：支持导入 `.md`/`.markdown`、`.docx`、`.dfpkg`；支持导出 `docx`、`pdf`、`md`、`epub`、`zip`、`dfpkg`。GUI 运行时通过隐藏离屏 WebView 将 Mermaid 渲染为 PNG 嵌入 PDF/DOCX，公式渲染支持本机 `typst` 与内置 `mitex`。
- **静态站点发布**：支持将整个 Vault 或指定子树导出为纯 Go 驱动、内嵌瘦身版只读 SPA 的自包含静态站点（`kdoc`、`markdown`、`drawing`、PDF 与通用文件），支持任意子路径部署、客户端离线全文搜索、断链脱敏、安全增量覆写（`.guta-site-manifest.json`）、按需输出 `pdfjs/`（不含 `pdf_tools_bg.wasm`），并提供桌面端「发布静态站点」弹窗、本机一键 loopback 预览与 `guta publish` CLI 子命令。
- **WebDAV 增量同步与冲突处理**：同步 `{vault.json, nodes/, objects/}`（`.vault/` 本机派生状态不同步），支持增量拉取/推送、`kdoc`/`markdown` **Payload** 全量拉取、大对象 **Lazy Object Fetch**、热刷新保护、分级冲突合并以及保守安全 **Object** GC。
- **Proposal 与 AI 协作**：内置 AI 侧边栏（BYOK，支持 OpenAI-Compatible / Ollama 与 Anthropic Messages 流式调用），修改可通过提案（Proposal）差异对比工作流审阅。
- **MCP 集成**：内置本机 loopback Streamable HTTP 服务（`/mcp`），并提供 `guta mcp` stdio 模式，支持自动代理到 GUI 或 headless 纯 Go 直连 Vault。

## 环境要求

- **Go `1.27.3`**：直接通过 [go.mod](go.mod) 拉取 `github.com/jacktea/kdoc`；本地联调可在仓库根目录创建已忽略的 `go.work` 指向 `../kdoc`。
- **Node.js & `pnpm`**：用于构建前端离线编辑器资源（见 [frontend/package.json](frontend/package.json)）。
- **可选：`typst`**：导出 PDF/公式编译时使用，程序会自动探测 `PATH`、`/opt/homebrew/bin/typst`、`/usr/local/bin/typst`（Linux 下还会探测 `/usr/bin/typst`）。

## 构建与运行

前端构建产物 `frontend/dist` 会通过 `go:embed` 嵌入到 Go 二进制（见 [frontend/embed.go](frontend/embed.go)），因此首次编译或前端变更后需先构建前端。

```bash
# 1. 构建前端资源（本地联调 kdoc 可加 KDOC_LOCAL_DIR=../kdoc）
cd frontend && pnpm install && pnpm build && cd ..

# 2. 纯 Go 无 CGO 构建二进制
CGO_ENABLED=0 go build -o ./bin/guta ./cmd/guta

# 3. 启动桌面客户端
# 自动打开上次记录的 Vault，并启动本机 MCP Streamable HTTP 服务
./bin/guta

# 4. 可选：运行 macOS 桌面核心技术尖刺验证后退出
./bin/guta --spike-verify
```

## 一键编译打包

`scripts/build.sh` 将「前端构建 → MyGo CLI 跨平台编译与打包 → 校验和与构建信息」串成一条命令：

```bash
./scripts/build.sh                                 # 本机平台；macOS 产出 谷塔.app 与 .dmg
./scripts/build.sh -p darwin/universal             # Intel + Apple Silicon 通用包
./scripts/build.sh -p linux/amd64,windows/amd64    # 交叉打包 Linux / Windows 发布包
./scripts/build.sh --version 0.0.1 --test --clean  # 指定版本、构建前跑 go vet + go test、清空输出
```

- **默认流程**：`frontend/node_modules` 缺失时先 `pnpm install`（离线优先，失败自动联网），随后 `pnpm build`；Go 侧使用 MyGo CLI（`go tool mygo build`，配置见 `mygo.json`，`CGO_ENABLED=0`），前端资源经 `go:embed` 嵌入单一二进制。
- **版本号**：默认取 git tag/提交（首个版本为 `0.0.1`，无 tag 时为 `0.0.1-<commit>`，工作区脏追加 `-dirty`），并入各平台产物版本信息与文件名。
- **macOS 打包**：产出 `build/darwin-<arch>/谷塔.app` 与 `guta-<version>-<arch>.dmg`，自动从 `resources/icon.png` 生成图标并 ad-hoc 签名；正式分发请在 `mygo.json` 配置 Developer ID 签名与公证。
- **Windows 打包**：产出 `build/windows-<arch>/谷塔.exe`（GUI 子系统无控制台，嵌入图标、版本信息与 DPI manifest）；安装 NSIS（`makensis`）后额外生成 `guta-setup-<version>-<arch>.exe` 安装包。运行需要系统自带或已安装 WebView2 Runtime（Windows 10/11 通常自带）。
- **Linux 打包**：产出 `build/linux-<arch>/guta`、`guta.desktop`、图标、`.deb`、`.rpm`、`PKGBUILD`、`guta-<version>-linux-<arch>.tar.gz` 与 `install.sh`；运行需要 GTK 4.14+ 与 WebKitGTK 6.0（如 Ubuntu 24.04+、较新的 Fedora/Arch）。
- **产物与校验**：所有平台产物位于 `build/<os>-<arch>/`，并生成 `build/SHA256SUMS` 与 `build/build-info.txt`。
- **常用开关**：`--skip-frontend`（复用已有 `frontend/dist`）、`--skip-install`、`--no-dmg`、`--no-installer`、`--out <dir>`；完整用法见 `./scripts/build.sh --help`。

### GitHub Actions 持续集成与发布

`.github/workflows/ci.yml` 会在 push / pull request 时运行检查并打包全部平台：

- **检查**：`go vet`、`go test`、前端 `typecheck` / `test` / `build`。
- **macOS**：`darwin/universal`（Apple Silicon + Intel）`.app` 与 `.dmg`。
- **Windows**：`windows/amd64` 与 `windows/arm64` 的 NSIS 安装包（CI 自动安装 NSIS）及便携 zip。
- **Linux**：`linux/amd64` 与 `linux/arm64` 的 `.deb`、`.rpm`、`.tar.gz`。

推送 `v*` 标签（例如 `v0.0.1`）时自动创建 GitHub Release：由 `scripts/prepare-release.sh` 汇总各平台产物、生成 `SHA256SUMS`，并结合 [CHANGELOG.md](CHANGELOG.md) 生成带下载表格、安装说明与更新内容的中文 Release 页面。

## 测试与检查

```bash
# Go 单元测试（无 CGO）
CGO_ENABLED=0 go test ./...

# 前端类型检查与测试
cd frontend && pnpm typecheck && pnpm test
```

## 常用快捷键

以下宿主快捷键由 Go 桌面外壳接管，其余编辑快捷键保留在编辑器内（见 [internal/desktop/shell.go](internal/desktop/shell.go)）：

| 快捷键 | 功能 |
| :--- | :--- |
| `Cmd+P`（`Mod-p`） | 打开命令面板 |
| `Cmd+S`（`Mod-s`） | 保存/刷盘当前标签 |
| `Cmd+W`（`Mod-w`） | 关闭当前标签 |
| `Cmd+T`（`Mod-t`） | 新建/打开标签 |
| `Cmd+Shift+F`（`Mod-Shift-f`） | 全局搜索 |

## 静态站点发布（`guta publish`）

`guta publish` 以纯 Go 无 CGO 模式将 Vault 导出为可通过浏览器只读访问的静态站点目录（全相对路径，兼容 GitHub Pages / Cloudflare Pages / Nginx / S3 及任意子路径托管）：

```bash
# 发布整个 Vault 到指定目录（默认读取 <VaultRoot>/.vault/publish_config.json）
./bin/guta publish --vault /path/to/vault --out ./site-dist

# 发布指定子树、排除标签并关闭 PDF 批注导出
./bin/guta publish \
  --vault /path/to/vault \
  --out ./site-dist \
  --title "Team Docs" \
  --subtitle "Read-only knowledge base" \
  --locale en \
  --root-node <node-id> \
  --exclude-tag private,draft \
  --include-pdf-annotations=false

# 使用外部配置文件，输出 JSON 报告，或发布后启动本机预览
./bin/guta publish --config ./publish.json --out ./site-dist --json
./bin/guta publish --vault /path/to/vault --out ./site-dist --serve --port 8080 --open

# 目标目录非空且不含 .guta-site-manifest.json 时需显式传入 --force
./bin/guta publish --vault /path/to/vault --out ./existing-dir --force
```

- **Vault 定位优先级**：`--vault` → `GUTA_VAULT_PATH` → `active-vault.json`。
- **配置覆盖优先级**：CLI flags → `--config` 指定文件 → `<VaultRoot>/.vault/publish_config.json` → 默认值。
- **常用参数**：`--vault`、`--out`、`--config`、`--title`、`--subtitle`、`--locale`（`zh` / `en`）、`--root-node`、`--home-node`、`--exclude-tag`（可重复或逗号分隔）、`--include-pdf-annotations`（默认 `true`）、`--force`、`--serve`、`--port`（默认 `0` 随机空闲端口）、`--open`（需配合 `--serve`）、`--json`。
- **按需优化与安全覆写**：仅在发布集合包含至少一个 PDF 时输出 `pdfjs/`；重复发布时依据 `.guta-site-manifest.json` 清理已删除旧文档，并保留 `.git`、`CNAME` 等用户自有文件。

## MCP 接入

Guta 提供统一的 MCP 工具注册表（协议版本 `2025-03-26`），支持两种传输方式：

### 1. Stdio 模式（推荐给外部 Agent）

```bash
./guta mcp
```

- **在线代理**：若 GUI 正在运行，会自动探测 `runtime/mcp-runtime.json`，携带 Bearer token 代理请求到本机 `/mcp`。
- **离线 headless**：若 GUI 未运行，会以纯 Go 模式打开 Vault（优先级：`GUTA_VAULT_PATH` → `active-vault.json` → 描述文件中的 `vault_root`）。此时界面相关工具（`ui_open_doc`、`ui_open_diff`）会返回 `ui_unavailable`；导出 PDF/DOCX 时若包含 Mermaid 图表，会在结果中返回 `mermaid_degraded` 与 `mermaid_guidance` 降级提示。

MCP 客户端配置示例：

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

### 2. Streamable HTTP 模式

GUI 启动后自动监听本机 loopback `/mcp`，具体地址、端口与 Bearer token 可在本地运行时目录的 `mcp-runtime.json` 中读取（文件权限 `0600`）。

### 已注册工具（15 个）

| 分类 | 工具名 | 说明 |
| :--- | :--- | :--- |
| 检索与读取 | `vault_list_tree` | 列出 Vault 目录树 |
| | `vault_search` | 混合 FTS5 全文搜索 |
| | `doc_get_links` | 查询文档出链/反向链接 |
| | `doc_read` | 读取文档内容与块结构 |
| 写入与传输 | `doc_create` | 创建新文档 |
| | `doc_update_meta` | 更新文档元信息 |
| | `doc_patch_blocks` | 按块提交补丁/修改 |
| | `doc_import` | 离线导入 `.docx`、`.md`/`.markdown`、`.dfpkg` |
| | `doc_export` | 离线导出为 `docx`、`pdf`、`md`、`epub`、`zip`、`dfpkg` |
| 提案工作流 | `proposal_list` | 列出待处理/历史提案 |
| | `proposal_resolve` | 采纳或拒绝提案 |
| 同步 | `sync_status` | 查看 WebDAV 同步状态 |
| | `sync_trigger` | 手动触发同步 |
| 桌面界面 | `ui_open_doc` | 在 GUI 中打开指定文档 |
| | `ui_open_diff` | 在 GUI 中打开差异审阅视图 |

## 内置 AI 侧边栏（BYOK）

- 支持两类协议（见 [internal/llm/settings.go](internal/llm/settings.go)）：
  - `openai_compatible`（兼容 OpenAI、本地 Ollama 等，默认 `https://api.openai.com/v1`）
  - `anthropic`（Anthropic Messages API，默认 `https://api.anthropic.com`）
- API Key 仅保存在系统凭据存储（macOS Keychain / Windows Credential Manager / Linux Secret Service），配置文件 `ai-settings.json` 中只持久化 `secret_ref` 引用名。

## 本地配置、密钥与环境变量

以下文件均存放在本机应用支持目录中（如 macOS 下 `~/Library/Application Support/guta`），**不会写入同步 Vault 目录**：

| 文件 | 用途 |
| :--- | :--- |
| `active-vault.json` | 记录当前激活的 Vault 路径，供 GUI 启动与 headless `guta mcp` 复用 |
| `runtime/mcp-runtime.json` | 运行中 GUI 的 MCP HTTP 端口、URL、PID、Token 与 `vault_root` |
| `runtime/mcp-token` | 持久化的 256-bit Bearer token（权限 `0600`） |
| `runtime/ai-settings.json` | 内置 AI 侧边栏 Provider 列表与 `auto_apply` 设置（不含明文 Key） |

WebDAV 密码与 AI Provider API Key 统一存储在系统凭据存储（macOS Keychain / Windows Credential Manager / Linux Secret Service；Linux 需要 libsecret 与可用的 Secret Service，例如 GNOME Keyring 或 KWallet）。

支持的环境变量：

| 变量名 | 说明 |
| :--- | :--- |
| `GUTA_APP_SUPPORT_DIR` | 覆盖本地应用支持目录 |
| `GUTA_RUNTIME_DIR` | 覆盖运行时目录（默认 `<APP_SUPPORT_DIR>/runtime`） |
| `GUTA_VAULT_PATH` | 在 headless `guta mcp` 模式下显式指定 Vault 路径 |

## 目录结构

```text
cmd/guta/           桌面端与 `guta mcp` CLI 入口
frontend/           React + Vite 前端壳与 @jacktea/kdoc-* 集成
internal/app/       核心应用服务（导入导出、静态站点发布编排、同步、冲突合并、Proposal、GC）
internal/sitepublish/ 静态站点发布核心（配置、范围规划、多格式导出、断链脱敏、清单写入与本机预览）
internal/desktop/   mygo 桌面外壳、WebView 桥接、协议处理、离屏 Mermaid 与 AI UI
internal/vault/     单 Vault 存储（nodes/ 与 objects/）、树、回收站、SQLite FTS5 索引与监听
internal/vault/adapters/kdoc/  KDoc 文档校验、内容提取与内嵌引用扫描适配器
internal/websync/   WebDAV 同步引擎、时钟与冲突检测
internal/mcp/       MCP 协议实现（Streamable HTTP、stdio 代理/headless 与工具注册表）
internal/agent/     内置 AI Agent 服务与工具调用编排
internal/llm/       OpenAI-Compatible / Anthropic 流式客户端与本地配置
internal/export/    Mermaid 与 Typst/mitex 导出管线
internal/secretstore/ 系统钥匙串凭证存储抽象
internal/platform/  跨平台目录、active-vault 与 Typst/字体环境探测
docs/               架构设计与开发规范文档
```

## 相关文档

- [领域术语表](GLOSSARY.md)
- [架构与设计文档](docs/architecture-and-design.md)
- [多格式知识库与插件化架构](docs/multi-format-plugin-architecture.md)
- [ADR-0006：格式无关节点结构与统一内容寻址对象存储](docs/adr/0006-format-agnostic-nodes-and-objects.md)
- [DocFabric 重构规范](docs/docfabric-refactoring-spec.md)
- [Agent 指南](AGENTS.md)
