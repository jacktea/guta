# Guta 本地优先个人知识库 — 架构与协议设计

> 本文档已于 2026-12-21 完成架构评审并定稿核心设计决策。
>
> **演进文档**：多类型文档（PDF、Office、原生 Markdown、自研画板）与插件化架构设计见 [multi-format-plugin-architecture.md](./multi-format-plugin-architecture.md)，领域术语见 [GLOSSARY.md](../GLOSSARY.md)，核心取舍见 [docs/adr/](./adr/)。

## 1. 项目定位、技术选型与平台边界

- **项目定位**：独立仓库的本地优先（Local-first）个人知识库桌面客户端，与 `DocFabric` 保持单向消费核心包关系：
  - **Go 侧**：正式发布引用标准 Go 子模块 `github.com/jacktea/DocFabric/pkg`（`kdoc` 与 `transfer`）；本地联调期通过 `go.work` 指向邻近 `../DocFabric/pkg`。*注：实代码核对确认 `pkg/transfer` 导出分布在 `types.go`、`bundle.go`、`resolver.go` 与各格式子包内（无独立 `ports.go`）。*
  - **前端侧**：优先通过 `DocFabric` 的 `pnpm pack:editor-sdk -- --bundle` 产出单包 `@docfabric/kdoc-editor-bundle` 离线 `.tgz`（或私有 npm Registry）消费，同时兼容分包消费。*注：实代码核对确认 `KdocDiffViewProps.onDecisionChange` 实际签名为 `(decisions, change)`，集成时以实际 TS 类型为准。*
- **平台与构建范围**：首期聚焦 **macOS 桌面端**交付与验证，全栈严格保持纯 Go（`CGO_ENABLED=0`）与跨平台抽象（不绑定不可替换的平台私有特性），Windows / Linux 后续补齐打包与 CI。
- **桌面混合 UI 架构（`egoist/mygo`）**：
  - **Native GPU UI（`mygo/ui`）**：主窗口框架、侧边栏目录树、多标签栏、全局命令面板（`Mod-p` / `Cmd+P`）、全文检索列表、AI 对话侧栏、WebDAV 同步状态、元数据冲突选择面板与设置页。
  - **单主 `ui.WebView` 复用**：主内容区仅维护 **1 个复用 `ui.WebView`**，按需在 `@docfabric/kdoc-editor`（富文本/块级编辑）与 `@docfabric/kdoc-diff`（同步冲突与 AI 提案合并）间切换。Go 侧缓存各 Tab 的元数据状态、滚动位置与视图模式；切换 Tab / Diff / 窗口失焦前同步将编辑器防抖草稿落盘，以最小内存开销支持多标签。
  - **浮层与快捷键路由**：
    - `[[` 双链选择器与块级悬浮菜单留在 WebView React 内按光标定位渲染（通过 MyGo Bind 调用 Go 检索服务）；全局命令面板、AI 侧栏与同步弹层由 `mygo/ui` 原生绘制。
    - **`Mod-k` 保留给编辑器内插入超链接**，全局命令面板改用 `Mod-p`（或 `Mod-Shift-p`）。将 `["Mod-p", "Mod-s", "Mod-w", "Mod-t", "Mod-Shift-f"]` 传入 `KdocEditor.ignoredShortcuts`，经 `onHostShortcut` 统一路由至 Go 宿主；`Mod-z`/`Mod-Shift-z`/`Mod-b`/`Mod-i` 等文本编辑键留在 ProseMirror 内处理。

```text
+-----------------------------------------------------------------------+
|  MyGo Desktop App (单一 Go 二进制, CGO_ENABLED=0)                     |
|  +-------------------------------+---------------------------------+  |
|  | Native UI (mygo/ui, GPU)      | Single Reused ui.WebView        |  |
|  | - 目录树 / Tab 栏 / Cmd+P     | - @docfabric/kdoc-editor        |  |
|  | - AI 侧栏 / 同步状态 / 元数据 | - @docfabric/kdoc-diff (merge)  |  |
|  |   冲突合并面板                | - [[ 双链选择器 (React 内)      |  |
|  +---------------+---------------+----------------+----------------+  |
|                  | Go 直接调用                    | Bind + mygo://    |
|  +---------------v--------------------------------v----------------+  |
|  | Local Application Core (Go)                                     |  |
|  | - DocFabric/pkg/kdoc      (AST校验/ExtractIndex/ApplyBlockOps)  |  |
|  | - DocFabric/pkg/transfer  (DOCX/Typst PDF/MD/EPUB/DFPKG)        |  |
|  | - internal/vault          (节点信封 + objects/ + go-sqlite3 FTS5) |  |
|  | - internal/webdav         (ETag + 双层哈希增量同步 + BlobCipher) |  |
|  | - internal/agent          (LLM Client + SecretStore + MCP Server)|  |
|  | - Hidden Offscreen WebView (仅导出时按需批量渲染 Mermaid PNG)    |  |
|  +-----------------------------------------------------------------+  |
+-----------------------------------------------------------------------+
```

## 2. 本地 Vault 目录结构与数据模型

- **工作区基数**：首期支持**单一激活 Vault**（单窗口聚焦一个 Vault 根目录，支持在设置页切换/打开其他 Vault 目录，同一时间仅激活并同步一个 Vault）。
- **核心隔离原则**：**同步区（纯文件、确定性、无数据库）与本机运行区（`.vault/` 派生索引、同步水位、缓存）严格物理隔离**。绝不将 SQLite 数据库文件纳入 WebDAV 同步。

```text
<VaultRoot>/
├── .vault/                           # 【不同步】仅本机状态，删掉可全量重建
│   ├── index.db                      # 纯 Go SQLite (ncruces/go-sqlite3, WAL)：FTS5 全文检索、反向链接、标签、资产索引
│   ├── sync_state.db                 # WebDAV 同步状态表（path -> etag, file_sha256, content_hash, remote_mtime, local_dirty）
│   ├── proposals/                    # AI Agent 生成的待审阅修订（<proposal_id>.json）
│   ├── conflicts/                    # WebDAV 同步冲突暂存（<node_id>.remote.<ts>.json）
│   └── cache/                        # PDF 导出预览缓存、Mermaid 渲染缓存、图片缩略图
│
├── vault.json                        # 【同步】Vault 元数据（vault_id, schema_version: 3）
├── nodes/                            # 【同步】纯结构节点信封权威数据区
│   └── <node_id>.json                # 单节点信封（folder 与所有文档同构，不含内联正文）
└── objects/                          # 【同步】内容寻址 Object 区（不可变，天然去重无冲突）
    └── <sha256前2位>/
        └── <sha256>.<ext>            # 所有文档 Payload、内嵌资源与 Sidecar Object
```

### 2.1 关键设计契约

- **Folder + Page-as-Folder 统一节点模型**：
  - `nodes/<node_id>.json` 采用 ULID/UUID 命名，通过外层 `kind: "folder" | "document"` 区分纯 **Folder**（无 `payload`/`sidecars`/`meta`）与文档 **Node**（含开放 `doc_type` 与外置 **Payload**）。
  - **同时支持纯目录与容器文档（Page-as-Folder）**：`folder` 与 `document` 均可作为其他节点的 `parent_id`，1:1 对齐 `DocFabric/pkg/transfer.BuildSpaceBundle` 的 `NodeKindFolder` 与 `IsContainerDoc` 模型。重命名或拖拽移动目录仅改写信封字段，不触发 WebDAV `MOVE`。
- **级联软删除与恢复**：
  - 删除含子节点的 `folder` 或容器 `document` 时，执行**级联软删除**：递归为当前节点及所有未删后代写入相同的 `deleted_at`（及同一 `deleted_batch_id`）。
  - 恢复子节点时，若原 `parent_id` 仍处于软删态，由用户选择**连带恢复祖先链路**或**挂回根目录（`parent_id: null`）**。
- **双层版本与哈希契约**：
  - **`rev`（单调递增整数）**：每次本机写盘（含 UI 编辑保存与 MCP `apply`）递增，用于本机并发控制与 MCP `doc_patch_blocks(base_rev)` 乐观锁。
  - **`content_hash`（`sha256:...`）**：统一为 `"sha256:" + payload.object_id`（`folder` 为空；`kdoc` 写入 **Object** 前先做规范化 JSON 序列化），用于快速判断双端 **Payload** 是否一致；`sidecars` 变更不改变 `content_hash`，但仍会通过 `file_sha256` 触发同步。
  - **`file_sha256`（仅存本机 `sync_state.db`）**：基于整份 **Node Envelope** 规范化 JSON（含 `title`/`parent_id`/`sort_order`/`tags`/`deleted_at`/`payload`/`sidecars`/`meta`）计算，用于 WebDAV 伪冲突消除与精准区分「仅元数据冲突」「伴生对象冲突」和「正文冲突」。
- **跨文档双链契约**：
  - 在 KDoc V1 AST 内部，跨文档双链**必须使用标准 `documentLink` mark**（携带 `occurrenceId`/`documentId`/`blockId`），不得把 `kdoc://doc/<doc_id>` 写入普通 `link.attrs.href`。
  - 在 Markdown / MCP `doc_read` / `kdoc-diff` 源码视图中，由 `pkg/transfer/markdown`（`Options{IncludeBlockIDs: true, UseKDocURIs: true}`）双向编解码为 `[title](kdoc://doc/<doc_id>[#<block_id>])`；编辑器接入 `onRequestDocumentLink` 与 `resourceAdapter.resolveDocumentTitle`。
- **内容寻址附件与 `mygo.Protocol` 加载**：
  - 磁盘路径为 `objects/<sha256前2位>/<sha256>.<ext>`，而 KDoc `image.attrs.assetId` 与 `attachment.attrs.assetId` **仅存储纯 `<sha256>`（不含 `.` 扩展名）**，以符合 KDoc `id` 正则（`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`）；实际扩展名由本地 `.vault/index.db` 的 `objects` 表映射解析。
  - WebView 中强制传入 `imageSourceMode="asset-only"` 与 `allowedImageSchemes: ["mygo"]`，通过 **`mygo.Protocol` 自定义协议（`mygo://asset/<sha256>`）** 由 Go 流式响应本地资产（零 TCP 端口暴露，回环 HTTP 仅作测试兜底）；禁止粘贴图片时静默降级为 Base64。
- **`drawingBlock` 跨库兼容策略**：
  - Guta 作为本地知识库不连接 DocFabric 画板后端，编辑器 `insertKinds` 屏蔽新建 `drawingBlock` 入口。
  - 导入 `.dfpkg` 遇到 `drawingBlock` 时，提取随包导出的 SVG/PNG 快照作为只读静态预览（无快照时展示占位摘要），并**完整保留原始 `drawingBlock` AST 节点不被改写**，保障跨库导出往返零数据丢失。
- **纯 Go SQLite 与中文 FTS5 检索**：
  - 采用 **`github.com/ncruces/go-sqlite3`**（WASM-to-Go，纯 Go `CGO_ENABLED=0`，开启 WAL 模式以支持 `guta mcp` 无头模式并发读）。
  - 在 Go 侧通过 `RegisterFTS5Tokenizer` 注册**自定义中英混合 FTS5 Tokenizer**（中文采用词典/二元切片，英文按词与前缀），配合 `pkg/kdoc.ExtractIndex` 建块级 FTS5 索引，使 `vault_search` 稳定返回高精度命中文档、高亮片段与 `block_id` / `top_level_block_id`。
  - **分词器名与产品名解耦**：FTS5 会把 tokenizer 名写进 `fts_docs` / `fts_blocks` 的建表 SQL，因此 tokenizer 名固定为 `mixed_cjk`，**不得随应用/项目改名而改**；同时保留旧名 `gota_mixed`、`guta_mixed` 作为别名注册，使旧版本建好的 `.vault/index.db` 无需删库即可打开。若索引库引用了当前构建未注册的分词器名，打开时会仅重建派生的 `fts_docs` / `fts_blocks`（保留 `objects`、`remote_objects` 等其余索引行）后再全量重建索引；`index.db` 文件级损坏才走整库重建。

### 2.2 单节点信封（Node Envelope v3）格式

```json
{
  "id": "01JXYZ...",
  "kind": "document",
  "doc_type": "kdoc",
  "title": "架构设计笔记",
  "parent_id": "01JABC...",
  "sort_order": 1000,
  "tags": ["architecture", "go"],
  "rev": 12,
  "created_at": "2026-12-20T10:00:00Z",
  "updated_at": "2026-12-20T22:00:00Z",
  "deleted_at": null,
  "deleted_batch_id": null,
  "content_hash": "sha256:aaa...",
  "payload": {
    "object_id": "aaa...",
    "filename": "doc.kdoc.json",
    "mime_type": "application/vnd.docfabric.kdoc+json",
    "byte_size": 1240,
    "schema_version": 1
  },
  "sidecars": {},
  "meta": {}
}
```

> 说明：`kind` 为 `"folder"` 时，不包含 `doc_type`/`payload`/`sidecars`/`meta` 且 `content_hash` 为空串；`kind` 为 `"document"` 时，`doc_type` 须满足 `^[a-z0-9][a-z0-9._-]{0,63}$`，正文一律作为不可变 **Object** 存储在 `objects/`，并由 `payload` 引用（`kdoc` 校验与提取下沉至独立适配器 `internal/vault/adapters/kdoc`，`internal/vault` 核心包零 import `DocFabric/pkg/kdoc`）。

## 3. WebDAV 同步协议设计

协议仅依赖标准 WebDAV 方法（`PROPFIND`、`GET`、`PUT`、`HEAD`、`DELETE`、`MKCOL`），兼容坚果云、Nextcloud、群晖 NAS、Nginx WebDAV 等服务端。

### 3.1 同步触发、防误连与并发保护

- **混合触发策略**：
  - 编辑保存触发：WebView `onChange` 经约 **800ms 防抖**写盘（切 Tab、切 Diff、窗口失焦时同步 Flush），落盘时更新 `sync_state.db` 的 `local_dirty = 1` 与哈希，随后经 **3~5s 防抖**自动触发增量推送；
  - 远端拉取触发：应用启动时、主窗口重新聚焦时、后台定时轮询（如 60s）以及手动点击/MCP `sync_trigger` 触发；所有同步任务共用单飞互斥锁；
  - `fsnotify` 监听 `nodes/` 目录兜底外部磁盘改动（按 `doc_type` 适配器校验后重算哈希并更新索引）。
- **Vault 身份防误连**：首次绑定 WebDAV 远端目录时读取远端 `vault.json`；若远端已存在不同的 `vault_id`（或非 `{vault.json, nodes/, objects/}` 杂项目录冲突），立即拦截并提示用户确认，防止误覆写其他知识库。
- **远端增量发现**：对 `/nodes/` 发送一次 `PROPFIND (Depth: 1)` 获取 `href`、`getetag`、`getlastmodified`、`getcontentlength`；并与 `sync_state.db` 基线比对识别远端新增、更新与物理删除。

### 3.2 三向状态决策矩阵与分层冲突合并

比对基线（`last_synced_etag` / `last_synced_file_sha256`）、本地当前状态与远端当前状态：

1. **编辑态脏缓冲保护**：后台 WebDAV 准备对当前在主 `ui.WebView` 中打开的文档执行任何远端覆写前，**必须先向前端询问并 Flush 未落盘编辑缓冲区**；若存在未提交修改，视同本地已变更直接进入冲突流程，严禁盲目调用 `replaceDocument` 覆盖用户正在输入的内容。
2. **仅本地变更**：先确保文档引用的 `objects/` 已上传，再 `PUT` 节点文件（优先携带 `If-Match: <last_etag>`；服务端不支持时先 `HEAD` 复核 ETag），成功后更新水位线与 `local_dirty = 0`。
3. **仅远端变更**：
   - 远端更新：`GET` 下载 → `pkg/kdoc.Validate` 校验（`document` 节点）→ 写入 `.tmp` 后原子 `rename` 覆盖本地 → 更新 `index.db` → 若为当前打开文档且无脏缓冲，调用 `replaceDocument(next, { preserveSelection: true, addToHistory: false, emitUpdate: false })` 热刷新，避免触发 `onChange` 写盘回环；
   - 远端已被物理清理：若基线存在且 `local_dirty == 0`，本地同步物理删除；若 `local_dirty == 1` 则转为冲突保留本地。
4. **双端均变更（混合分层合并）**：
   - **伪冲突消除**：先比对双端整文件的规范化 `file_sha256`，一致则仅刷新水位线。
   - **真实冲突**：保留本地文件不覆盖，将远端副本落盘 `.vault/conflicts/` 并标记冲突：
     - **正文对比（`content_hash` 不同）**：打开 `@docfabric/kdoc-diff`（`mode="merge"`）进行块级可视化决策合并，调用 `mergeKdocDiff` 生成通过 KDoc V1 校验的正文；
     - **外层元数据对比（`title` / `parent_id` / `sort_order` / `tags` / `deleted_at`）**：在合并界面提供逐字段对比选择；若双端仅元数据不同而 `content_hash` 相同，则直接弹出轻量元数据确认面板而不进正文 Diff；`deleted_at` 冲突默认保守预选保留未删侧。
     - 合并保存后递增本地 `rev` 并按常规路径推送覆盖远端。

### 3.3 回收站物理清理、附件 GC 与 E2EE 扩展点

- **保守双阶段清理**：
  - 软删除节点超过保留期（默认 30 天）或用户手动「清空回收站」时，由清理任务对本地与远端发物理 `DELETE`；
  - 无引用 `objects/<ab>/<sha256>.<ext>` **不随删文自动并发删除**，仅提供手动触发的「清理未引用对象」：清理前全盘校验所有未删文档、软删文档、`.vault/proposals/` 与 `.vault/conflicts/` 均无引用（对声明 `HasInlineObjectRefs == true` 的 `kdoc`/`markdown` 等节点若本地 `payload` 不可读则置 `Unsafe = true` 拒绝删除），并支持避开最近 N 天新增远端对象的安全时间窗，确认安全后再同时清理本地与远端。
- **对象上传下载**：`objects/<ab>/<sha256>.<ext>` 不可变、无冲突。上传前对未标记已同步的哈希发 `HEAD` 探活，缺失才并发 `PUT`（并发度上限 4）；`kdoc` 与 `markdown` 的 **Payload** 默认全量拉取，其余大体积 **Object** 按需 **Lazy Object Fetch** 或后台补齐。
- **E2EE 扩展点**：同步读写层抽象 `BlobCipher` 接口，**首期仅实现明文直通（Noop）**；基于 Argon2id 的密钥派生、秘钥管理与密文格式延后至 Phase 2 落地。

## 4. AI Agent、本地 MCP Server 与离线导入导出

### 4.1 MCP Server 双模架构与内置 AI 侧栏

- **MCP 双模协同**：所有业务能力在 Go 层统一实现，同时支持两种接入方式：
  - **Streamable HTTP（GUI 主进程常驻）**：监听 `127.0.0.1:<port>/mcp` + 持久化随机 Bearer Token，并将当前端口与 Token 写入本机运行态描述文件（供外部工具发现）；
  - **`guta mcp` CLI 子命令（stdio 传输）**：启动时先探测运行态文件——若 Guta GUI 存活则自动作为轻量代理透传至 GUI 的 HTTP MCP 端点（完整支持 `ui_open_*` 与 Mermaid 导出）；若 GUI 未启动则以纯 Go 无头模式直连当前 Vault（借助 SQLite WAL 并发安全读写，仅 `ui_open_*` 返回需启动 GUI 的提示）。
- **内置 AI 对话侧栏**：
  - Go 内置统一 LLM Client，支持 **OpenAI-Compatible（含自定义 Base URL / 本地 Ollama）与 Anthropic Messages API（BYOK）**；
  - API Key 与 WebDAV 密码通过跨平台 `SecretStore` 抽象存储于系统凭据库（macOS 首期对接 Keychain）；
  - 对话默认注入当前打开文档与选中块上下文；调用文档修改能力时**默认走 `propose` 生成待审阅提案**（可在设置中切换为直接 `apply`）。

### 4.2 MCP Tool 清单与 Proposal 生命周期

| 分组 | Tool 名称 | 核心参数 | 行为与设计要点 |
| :--- | :--- | :--- | :--- |
| **检索与图谱** | `vault_list_tree` | `parent_id?`, `tag?`, `include_deleted?` | 返回轻量节点树元数据（含 `kind: folder\|document`、`rev`，不含正文，节省 Token） |
| | `vault_search` | `query`, `tags?`, `limit?` | 基于 `ncruces/go-sqlite3` 自定义中文 FTS5 与 `pkg/kdoc.ExtractIndex.Blocks` 返回命中文档、高亮片段及精确 `block_id` / `top_level_block_id` |
| | `doc_get_links` | `doc_id` | 返回文档的出链与反向链接列表（源自 `ExtractIndex.DocLinks`） |
| **结构化读取** | `doc_read` | `doc_id`, `format?`, `block_ids?` | 返回当前 `rev` 与内容；`format` 默认 `markdown_annotated`（统一使用 `pkg/transfer/markdown` 的 `<!-- id=<block_id> -->` 锚点与 `kdoc://` URI）；支持 `outline` 与 `kdoc_json`；支持 `BlockIDFilter` 局部读取长文 |
| **编写与修改** | `doc_create` | `title`, `kind?`, `parent_id?`, `markdown?`, `kdoc?`, `tags?` | 默认直接建新文档或目录（不抢占当前编辑视图）；优先接受 `markdown` 在 Go 侧解析为 KDoc，落盘前强制 Schema 校验 |
| | `doc_patch_blocks` | `doc_id`, `base_rev`, `ops[]`, `mode?` | 核心写工具：按 `block_id` 执行 `insert_after` / `insert_before` / `replace` / `delete` / `move`（复用 `pkg/kdoc.ApplyBlockOps`，保护结构壳节点并返回可自愈错误）；`mode="propose"`（默认）生成待审提案，`"apply"` 直接生效；若 `"apply"` 命中当前打开文档则通过 `replaceDocument(..., { addToHistory: true })` 刷新以支持 `Cmd+Z` 撤销 |
| | `doc_update_meta` | `doc_id`, `title?`, `parent_id?`, `sort_order?`, `tags?`, `mode?` | 修改标题、目录归属、排序、标签（默认 `apply`，可选 `propose`） |
| | `proposal_list` / `proposal_resolve` | `proposal_id`, `action: accept\|reject` | 列出或应用/拒绝 Agent 修改提案。**过期处理**：若待审期间用户编辑原文档导致 `doc.rev != proposal.base_rev`，禁止直接盲覆，改为以最新本地文档 vs 提案目标进 `kdoc-diff` 可视化合并 |
| **导入导出** | `doc_import` | `file_path`, `parent_id?` | 调用 `pkg/transfer` 导入 `.docx` / `.md` / `.dfpkg`，内嵌图片自动落盘 `objects/`（AST 内仅存纯 `<sha256>`）；遇 `drawingBlock` 静态展示随包快照并保留原始 AST 节点 |
| | `doc_export` | `doc_ids[]`, `format: docx\|pdf\|md\|epub\|zip\|dfpkg`, `out_path` | 调用 `pkg/transfer`（`BuildSpaceBundle`/`ExportBundle` 等）离线导出；含 Mermaid 图表时先经 `CollectUniqueMermaidDiagrams` 交由隐藏离屏 WebView 批量预渲染 PNG 后注入 `MermaidResolver` |
| **同步与 UI** | `sync_status` / `sync_trigger` | `dry_run?` | 查询待同步/冲突列表，或触发一次 WebDAV 同步 |
| | `ui_open_doc` / `ui_open_diff` | `doc_id`, `proposal_id?` | 驱动 MyGo 主窗口切换文档，或直接弹出 `kdoc-diff` 审阅/合并视图 |

### 4.3 离线导出资源分发与 Mermaid 管线

- **Typst / 字体 / `mitex` 分发策略**：
  - 将精简后的 `mitex` 公式包缓存（`CompilerConfig.PackageCacheDir`）**随应用安装包内置**，避免离线公式编译降级；
  - `typst` 二进制（`CompilerConfig.BinPath`）与系统字体（`CompilerConfig.FontPaths`）**优先自动探测本机已安装路径与系统字体目录**，缺失时在导出/设置界面引导用户一键按需下载或指定路径，避免首期安装包体积过度膨胀。
- **Mermaid 离线预渲染管线**：导出包含 Mermaid 图表的文档至 PDF / DOCX 时，采用**独立的隐藏离屏 `WebView`（`WindowOptions{Hidden: true}`）** 复⽤渲染，批量执行 `CollectUniqueMermaidDiagrams` 转换为 PNG 并注入 `MermaidResolver`，全程不干扰主编辑区焦点与浏览状态。

## 5. 开发前优先验证的技术点

1. **MyGo 焦点与全局快捷键透传**：验证 `ui.WebView` 启用 `ignoredShortcuts: ["Mod-p", "Mod-s", "Mod-w", "Mod-t", "Mod-Shift-f"]` 并保留 `Mod-k` 为编辑区插链接后，各快捷键在焦点位于 WebView 内外时向 `mygo/ui` 宿主的路由稳定性。
2. **`mygo.Protocol` 本地资产流式通道**：验证 `mygo://asset/<sha256>` 配合 `KdocEditor` / `KdocDiffView` 的 `allowedImageSchemes: ["mygo"]` 与 `imageSourceMode="asset-only"` 在 WKWebView 下的图片渲染、大附件读取与安全隔离表现。
3. **`ncruces/go-sqlite3` 自定义中文 FTS5 分词器**：在 `CGO_ENABLED=0` 与 WAL 模式下验证自定义中英混合 Tokenizer 的构建体积、索引重建耗时与搜索召回质量。
4. **隐藏离屏 `WebView` 与 Typst 自动探测流水线**：验证 `WindowOptions{Hidden: true}` 批量预渲染 Mermaid PNG 的首帧启动耗时与内存回收，以及本机 `typst` + `FontPaths` + 内置 `mitex` 缓存的离线 PDF 编译稳定性。
