# DocFabric 资产抽离与改造需求及技术方案

本文档用于指导在 **DocFabric** 仓库中完成可复用资产的解耦与增强改造，使其 Go 核心引擎（`pkg/kdoc` / `pkg/transfer`）与前端编辑器/对比组件（`@docfabric/kdoc-editor` / `@docfabric/kdoc-tiptap` / `@docfabric/kdoc-renderer` / `@docfabric/kdoc-markdown` / `@docfabric/kdoc-diff`）能够被外部本地桌面客户端（如 `gota`）无侵入复用，同时 100% 保持 DocFabric 现有服务端与管理端契约稳定。

> 本规格已于 2026-12-21 根据 DocFabric 代码现状与评审共识修订，与 DocFabric 仓库内的 `ADR-081`、`docs/design/reusable-kdoc-transfer-and-editor-sdk-spec.md`、`docs/plans/reusable-kdoc-transfer-and-editor-sdk-plan.md` 及 Epic `P2-E35`（`P2-T164`～`P2-T168`）保持一致。

## 1. 改造总目标、硬性约束与分发方式

1. **零基础设施污染**：抽离出的 Go 共享库不得依赖 PostgreSQL（`pgx`/`sql`）、S3/RustFS SDK、Meilisearch、HTTP 业务框架、OpenAPI DTO（`coreapi` / `oapi-codegen/nullable`）或组织权限模型。
2. **纯 Go 无 CGO & Go 1.27.5 统一**：DocFabric 全仓与共享子模块 `pkg` 统一升级至 **Go `1.27.5`**（模块声明 `go 1.27.0`），确保 `CGO_ENABLED=0` 可跨平台编译并通过全量单测，适配 `egoist/mygo`。
3. **双向兼容**：DocFabric 现有 `backend/cmd/server`、`backend/cmd/worker` 通过边界层适配继续使用原有 DB/S3 实现，现有 `pnpm toolchain:check && pnpm validate-contracts && pnpm codegen:check && pnpm lint && pnpm test && pnpm build` 必须 100% 通过。
4. **分发方式**：
   - **Go 侧（`pkg`）**：DocFabric 已为 public 仓库，通过标准 Go 子模块 Tag `pkg/v0.x.y`（模块路径 `github.com/jacktea/DocFabric/pkg`）分发；本地联调时 Gota 可通过 `go.work` 临时指向本地 `../DocFabric/pkg`。
   - **前端侧**：5 个 `@docfabric/kdoc-*` 包（及可选单包 Bundle `@docfabric/kdoc-editor-bundle`）优先发布至**私有 npm Registry**（如 GitHub Packages 私有包或自建 Verdaccio），同时仓库保留 `pnpm pack:editor-sdk` 脚本产出标准 `.tgz`（自动将 `"workspace:*"` 替换为精确版本）供离线分发与仓库外冒烟验证。

## 2. Go 共享领域库抽离（`pkg/kdoc` + `pkg/transfer`）

### 2.1 前置解耦：拆分 `schema.gen.go` 与剥离 `coreapi`

基于 DocFabric 实际代码核对，`transfer` 核心（除 `transfer/source` 外）早已零 PG/S3 依赖，真正的迁移障碍有两处：

1. **`backend/internal/kdoc/schema.gen.go` 混装了 10 份服务端 Schema**：`scripts/api-codegen.mjs` 将 `publication-schema`（5 份）与 `package-schema`（5 份）与 KDoc V1 Schema 混装生成在 `backend/internal/kdoc/schema.gen.go`。拆分要求：
   - `pkg/kdoc` 仅内嵌 `packages/kdoc-schema/schema.json`（KDoc V1 权威 Schema）；
   - 其余 10 份 Publication / Package Schema 迁移到 `backend/` 独立生成文件（供 `backend/internal/publicationcontract` 与 `backend/internal/transfer/pkgschema` / 服务端使用）。
2. **`backend/internal/transfer` 反向依赖 `coreapi` 与 `oapi-codegen/nullable`**（200+ 处引用）：
   - 在 `transfer` 内定义领域原生类型（`Warning`/`ExportWarning`/`ImportWarning`/`ImportImageRef`/`ImportTreeNode`/`ImportBlockingError`/`ImportLinkStats`/`PDFOptions`/`EPUBOptions`/`CoverImageMode` 等），移除对 `backend/internal/coreapi` 与 `github.com/oapi-codegen/nullable` 的直接引用；
   - 在 `backend/` 边界层提供 `transfer <-> coreapi` 轻量映射函数。

### 2.2 模块与目录边界

```text
DocFabric/
├── go.work                  # 同时纳入 ./backend 和 ./pkg（go 1.27.0）
├── pkg/
│   ├── go.mod               # github.com/jacktea/DocFabric/pkg（go 1.27.0，纯 Go 无 CGO）
│   ├── kdoc/                # 迁移自 backend/internal/kdoc
│   │   ├── kdoc.go          # Validator、Validate / ValidateIntegrity / ValidateStructure
│   │   ├── schema.gen.go    # 仅内嵌 packages/kdoc-schema/schema.json
│   │   ├── migration.go     # Schema 版本校验与迁移
│   │   ├── document_links.go
│   │   ├── document_refs.go
│   │   ├── nesting.go       # 结构嵌套规则（深度 <= 3、禁 nested_table/tabs/columns 等）
│   │   ├── extract.go       # 新增：逐块纯文本(FTS5)、大纲、documentLink、全资产与画板引用提取
│   │   └── patch.go         # 新增：块级 Patch 引擎（自由块容器递归 + 结构壳节点保护）
│   └── transfer/            # 迁移自 backend/internal/transfer（不含 source/）
│       ├── bundle.go        # 保留 ExportBundle / BuildSpaceBundle / BuildSingleDocumentBundle 多文档管线
│       ├── resolver.go      # 保留 Resolver / MermaidResolver / DrawingResolver / FuncResolver
│       ├── ports.go         # 领域原生选项与便捷单文档导入导出封装
│       ├── markdown/        # KDoc <-> Markdown 双向转换（kdoc://doc|asset、BlockIDFilter）
│       ├── docx/            # KDoc <-> DOCX 双向转换
│       ├── epub/            # 保留：KDoc -> EPUB 导出
│       ├── nativepkg/       # 保留：.dfpkg 原生无损包编解码
│       └── typst/           # KDoc -> Typst -> PDF（FontPaths[]、PackageCacheDir、跨平台 sandboxEnv）
└── backend/
    └── internal/
        ├── transfer/source/ # 保留 PG/RustFS 读写与服务端 Adapter，留在 backend
        └── ...              # backend/internal/search 反向复用 pkg/kdoc.ExtractIndex
```

### 2.3 `pkg/kdoc` 数据载体与核心接口

**底层载体约定**：沿用 DocFabric 全仓现有 `map[string]any` 模型（绝不强造封闭 Go struct，避免 `additionalProperties: false` 与 `omitempty` 导致省略字段 vs 空串语义失真，例如 `image.attrs.altText`）。仅对提取索引与补丁操作使用强类型 Struct：

```go
package kdoc

// Document 与 Block 沿用 JSON object 载体（与 Validator / Migrator / transfer / ai 保持零转换一致）
type Document = map[string]any
type Block = map[string]any

// 1. 校验与迁移（复用现有实现，仅内嵌 KDoc V1 Schema）
func NewFormal() *Validator
func NewMigrator(schema any) (*Migrator, error)

// 2. 检索与图谱提取（供桌面端 SQLite FTS5、大纲、双链、附件 GC 及服务端 search/text.go 共用）
type ExtractedBlock struct {
    BlockID         string `json:"block_id"`
    TopLevelBlockID string `json:"top_level_block_id"`
    BlockType       string `json:"block_type"`
    HeadingLevel    int    `json:"heading_level,omitempty"`
    Text            string `json:"text"`
}

type HeadingItem struct {
    BlockID string `json:"block_id"`
    Level   int    `json:"level"`
    Text    string `json:"text"`
}

type DocumentLinkRef struct {
    OccurrenceID  string `json:"occurrence_id,omitempty"`
    SourceBlockID string `json:"source_block_id"`
    DocumentID    string `json:"document_id"`
    BlockID       string `json:"block_id,omitempty"`
}

type DrawingRef struct {
    DrawingID string `json:"drawing_id"`
    Version   int64  `json:"version"`
}

type ExtractedIndex struct {
    PlainText   string            // 去格式纯文本，按块换行拼接
    Blocks      []ExtractedBlock  // 逐块文本（支撑 FTS5 检索返回精确 block_id 与 top_level_block_id）
    Headings    []HeadingItem     // 供大纲视图与 MCP outline
    DocLinks    []DocumentLinkRef // 从 documentLink mark 提取跨文档链接（含 documentId/blockId）
    AssetIDs    []string          // 同时提取 image 与 attachment 的 assetId（供 WebDAV 同步与 GC）
    DrawingRefs []DrawingRef      // 画板引用（drawingId, version）
}

func ExtractIndex(doc Document) ExtractedIndex
```

**说明**：
- 抽离后，DocFabric 的 `backend/internal/search/text.go` 改为调用 `pkg/kdoc.ExtractIndex`（再叠加 `drawing_revisions.extracted_text`），消除两套 KDoc 遍历实现。
- **`RenderAnnotatedMarkdown` 不放在 `pkg/kdoc`**，统一收口在 `pkg/transfer/markdown`（见 §2.4），避免维护两套 Markdown 序列化器产生漂移。

### 2.4 `pkg/transfer` 多文档引擎、接口与 `kdoc://` 约定

1. **保留现有核心抽象，不退化为单文档接口**：
   - 保留 `ExportBundle`、`BuildSpaceBundle`、`BuildSingleDocumentBundle` 与 `Resolver` / `MermaidResolver` / `DrawingResolver` / `FuncResolver` 多文档管线（直接支撑 Gota `doc_export` 的 `doc_ids[]` 与 `zip` 打包导出）；
   - 在此基础上提供面向轻调用方的便捷入口（单文档/多文档 Markdown、DOCX、PDF、EPUB、`.dfpkg`）。
2. **Mermaid 图表预渲染约定**：
   - Go 侧不内置 JS/Mermaid 渲染引擎；继续沿用 `transfer.CollectUniqueMermaidDiagrams(bundle)` 与 `MermaidResolver`。
   - Gota 在导出含 Mermaid 块的文档到 PDF/DOCX 前，先提取去重 Mermaid 源码交由 WebView 预渲染为 PNG，再通过 `MermaidResolver` 注入 `ExportBundle`。
3. **带 BlockID 锚点的精简 Markdown 与 `kdoc://` 双向映射（收口至 `pkg/transfer/markdown`）**：
   - 沿用现有 `markdown.Options{IncludeBlockIDs: true}` 的锚点格式 **`<!-- id=<block_id> -->`**（统一替代旧草案的 `<!-- block:id -->`）；
   - 新增 `BlockIDFilter []string` 选项（非空时仅渲染指定块，用于 MCP `doc_read` 长文局部读取）；
   - **统一 `kdoc://` URI 双向编解码**：
     - 跨文档双链：`[label](kdoc://doc/<doc_id>[#<block_id>])` ↔ KDoc `documentLink` mark（含自动生成唯一 `occurrenceId`）；严禁将 `kdoc://` 写入普通 `link.attrs.href`（KDoc V1 正则仅允许 `http(s)://`、`mailto:`、`#anchor`）。
     - 资产图片：`![alt](kdoc://asset/<asset_id>)` ↔ KDoc `image` block（解析端同时向后兼容现有 `docfabric://asset/<asset_id>`）。
   - `markdown.Parse` 已支持 GFM、Callout（`> [!NOTE]` 等）、数学公式（`$$` / `$`）、Mermaid 围栏、表格与分栏，抽离时确保对新块自动执行唯一 BlockID 分配与 `NormalizeKDocArrays`（杜绝 nil slice 序列化为 JSON `null`）。
4. **Typst 离线 PDF 跨平台加固（`pkg/transfer/typst`）**：
   - `CompilerConfig` 升级支持 **`FontPaths []string`**（多个 `--font-path`，兼容单 `FontDir` 字段平滑过渡）；
   - 保留并显式暴露 **`PackageCacheDir string`**（传入 `TYPST_PACKAGE_CACHE_PATH`），确保离线 `mitex` 数学公式包可用；
   - 修复 `sandboxEnv()` 消除硬编码 Unix `PATH=/usr/local/bin:/usr/bin:/bin`，按运行平台构造最小安全环境（兼容 macOS / Linux / Windows）；
   - 编译在独立临时 `--root` 沙箱目录内执行并在结束后自动清理，不依赖容器环境变量。

## 3. 块级增量修改引擎（`pkg/kdoc/patch.go`）

将 Agent 修改文档的原子操作沉淀在 `pkg/kdoc`，供桌面端 MCP 与 DocFabric 服务端 AI（未来可替代 `mcp_admin.go` 的整文覆盖 `ToolErrLossyOverwrite`）共同复用。

### 3.1 分层两级策略：「自由块容器递归 + 结构壳节点保护」

- **允许递归按 `block_id` 操作的自由块容器**：`document` 顶层，以及 `callout`、`details`、`blockquote`、`column`、`tab`、`step`、`listItem`、`taskItem`、`tableCell`、`tableHeader` 的内部 `content` 数组（在 KDoc V1 Schema 中均接受同构 `$defs/block`）。
- **结构壳节点保护**：`tableRow`、`tableCell`、`tableHeader`、`tab`、`step`、`column`、`listItem`、`taskItem` 自身不允许直接用 Markdown 碎片增删；若 `target_block_id` 指向上述节点本身（或 `delete` 会使任意非根容器 `content` 为空、违反 `minItems: 1`），立即返回可自愈的结构化错误并指明外层容器的 `block_id`（如 `"block 'row_2' is a structural tableRow; replace the enclosing table 'tbl_1' instead"`）。
- `move` 允许同容器或跨自由块容器移动，最终统一通过 `nestingIssues`（禁止 `nested_table`/`nested_tabs`/`nested_columns`/`columns_in_table`，结构深度 `<= 3`）与 `NewFormal().Validate`。

### 3.2 数据结构与签名

```go
package kdoc

type BlockPatchOp struct {
    Op            string  `json:"op"`                       // "insert_after" | "insert_before" | "replace" | "delete" | "move"
    TargetBlockID string  `json:"target_block_id"`          // 目标块 ID；空字符串配合 insert_after 表示追加到文末
    AfterBlockID  string  `json:"after_block_id,omitempty"` // 仅 move 时使用
    Markdown      string  `json:"markdown,omitempty"`       // 优先模式：由 mdParser 转为 KDoc Blocks
    Blocks        []Block `json:"blocks,omitempty"`         // 精确模式：直接传 KDoc Block map（与 Markdown 二选一）
}

type PatchResult struct {
    Doc              Document `json:"doc"`
    AffectedBlockIDs []string `json:"affected_block_ids"`
    Warnings         []string `json:"warnings,omitempty"`
}

func ApplyBlockOps(
    doc Document,
    ops []BlockPatchOp,
    mdParser func(string) ([]Block, error),
) (*PatchResult, error)
```

### 3.3 安全与校验规则

1. **不可变执行（Copy-on-Write）**：在 `doc` 深拷贝上顺序应用 `ops`；任意一步失败（目标块不存在、命中受保护结构壳、删除导致容器为空、Markdown 解析失败、嵌套规则失败或 `NewFormal().Validate(nextDoc)` 不通过）直接返回包含具体 `op` 下标、字段路径及自愈提示的错误，不修改原文档。
2. **唯一 ID 与数组归一化**：新插入/替换产生的非 inline 块若缺 `id` 或与文档冲突，自动分配全局唯一 `blk_<id>` 并记录在 `AffectedBlockIDs`；写入前统一执行数组归一化（nil slice → `[]any{}`）。

## 4. 前端编辑器 / Diff SDK 独立消费与桌面端增强

涉及 5 个内部包：`@docfabric/kdoc-editor`、`@docfabric/kdoc-tiptap`、`@docfabric/kdoc-renderer`、`@docfabric/kdoc-markdown`、`@docfabric/kdoc-diff`。

### 4.1 独立打包与分发

- **补齐 `"files"` 字段与预编译 CSS**：5 个包目前均缺 `"files"` 字段且样式导出指向 `src/`。构建产物 `dist/` 须包含预编译的 `styles.css`、`theme.css`（展平 `kdoc-editor/styles.css` → `kdoc-renderer/styles.css` → `katex/dist/katex.min.css` 的链式 `@import` 并随包携带 KaTeX `.woff2` 字体资源）与完整 `.d.ts`，消费方安装后零依赖根脚本 `scripts/generate-kdoc-editor-styles.mjs`。
- **发布与离线打包**：支持向私有 npm Registry 发布 5 个包（或可选单包 `@docfabric/kdoc-editor-bundle`，仅外部化 `react`/`react-dom`，同时导出 `KdocEditor` 与 `KdocDiffView` 并共享同一份 `kdoc-renderer`/KaTeX/Mermaid 运行时）；并提供 `pnpm pack:editor-sdk` 脚本将 `"workspace:*"` 替换为精确版本产出可独立安装的 `.tgz`。

### 4.2 图片协议白名单与 `asset-only` 约束

- **本地资源白名单透传**：当前 `@docfabric/kdoc-renderer` 的 `isSafeRenderImageSrc` 默认 `allowHttp: false` 且拒绝自定义协议，编辑器/渲染器内共 12 处调用写死 `{ allowRelative: true }`。须在 `isSafeExternalImageSrc` / `isSafeRenderImageSrc` / `KdocResourceAdapter` 全链路支持显式配置：
  - `allowLoopbackHttp?: boolean`（仅放行 `127.0.0.1`、`[::1]`、`localhost` 的 `http://`）；
  - `allowedImageSchemes?: readonly string[]`（例如 `["mygo"]`，拒绝 `javascript:` / `vbscript:` / `file:`）。
- **强制 `asset-only` 与纯哈希 `assetId`**：Gota 集成 `KdocEditor` 时必须显式传入 `imageSourceMode="asset-only"`（防止缺省回退为 `external-allowed` 写入带 `src` 的非标准节点）并配置 `resourceAdapter`（`resolveImage` / `uploadImage` / `importExternalImage` / `resolveDocumentTitle`）；粘贴/拖入图片必须走 `uploadImage` 落盘，禁止静默降级为 Base64 data URI；`image.attrs.assetId` 与 `attachment.attrs.assetId` 仅存纯 `<sha256>`（无 `.` 扩展名，符合 KDoc `^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`）。

### 4.3 `KdocEditorHandle` 与快捷键透传

- **文档热更新与按块保选区**：扩展现有 `replaceKdocDocument`（新增语义化别名 `replaceDocument`）：

```ts
export interface ReplaceDocumentOptions {
  /** 尽量按 (blockId, textOffset, scrollTop) 保持当前光标与滚动位置（WebDAV 热更新传 true） */
  preserveSelection?: boolean;
  /** 是否压入 ProseMirror Undo 历史栈（Agent apply 传 true；初次加载或同步覆盖传 false） */
  addToHistory?: boolean;
  /** 是否触发 onChange / onValueChange / onKdocChange（WebDAV 远端覆盖必传 false，防止触发保存回环） */
  emitUpdate?: boolean;
}

export interface KdocEditorHandle {
  // ...现有方法
  replaceDocument(next: KDocDocument, options?: ReplaceDocumentOptions): boolean;
  scrollToBlock(blockId: string, options?: { highlightMs?: number }): boolean;
}
```

- **全局快捷键透传**：在 `KdocEditorProps` 增加：
  - `ignoredShortcuts?: readonly string[]`（如 `["Mod-k", "Mod-p", "Mod-s"]`）；
  - `onHostShortcut?: (shortcut: string, event: KeyboardEvent) => void`（WebView 内命中时经 IPC 通知宿主窗口）。
  - 覆盖范围必须包含：`KdocEditor.tsx` 的 `editorProps.handleKeyDown`（现硬编码拦截 `Mod-k`）、`extensions.ts` 的 `addKeyboardShortcuts` 以及 `ClassicToolbar.tsx` 的捕获期 `keydown` 监听。

### 4.4 `@docfabric/kdoc-diff` 新增块级可视化合并能力

当前 `@docfabric/kdoc-diff` 为纯只读展示组件，无法直接完成 WebDAV 冲突合并与 AI 提案逐块采纳。需新增：

- `mode?: "review" | "merge"`（默认 `"review"` 保持向后兼容）；
- `decisions?: Readonly<Record<string, "left" | "right">>` 与 `onDecisionChange?: (anchorId: string, choice: "left" | "right") => void`（及便捷“全部采用本地/全部采用远端”操作）；
- 纯函数 `mergeKdocDiff(left, right, diffResult, decisions): KDocDocument`：按决策生成合法合并文档，自动处理块 ID 去重并保证输出满足 KDoc V1 校验。

## 5. DocFabric 工程链条同步清单

新增根目录 `pkg/go.mod` 并纳入 `go.work` 后，以下 DocFabric 工程文件必须同步更新：

1. `go.work`：升级至 `go 1.27.0`，纳入 `./pkg`；
2. `deploy/docker/backend.Dockerfile`：`build` 与 `cli-dist` 阶段同步拷贝 `go.work` 与 `pkg/`（以及升级 `golang` base digest 至 `1.27.5`）；
3. `scripts/toolchain.mjs`：覆盖 `pkg/` 的 `gofmt`/`go vet`/`go test`/`go build`，并更新硬编码的 `backend/internal/kdoc/migration.go`；
4. `scripts/api-codegen.mjs`：拆分生成 `pkg/kdoc/schema.gen.go`（仅 KDoc V1）与 `backend/` 服务端 Schema；
5. `scripts/package-contract.mjs`、`.github/workflows/ci.yml`：同步路径与 Go 缓存依赖（`backend/go.sum` + `pkg/go.sum`）。

## 6. 分阶段 PR 拆分与验收标准（DoD）

| 阶段 / Issue | PR 范围 | 验收标准（Definition of Done） |
| :--- | :--- | :--- |
| **PR 0 / `P2-T164`** | 升级 DocFabric 工具链至 Go `1.27.5`（`.go-version`、`go.work`、`go.mod`、`backend.Dockerfile` digest、`toolchain.test.mjs`、文档与活跃脚本） | 1. `pnpm toolchain:check && pnpm codegen:check && pnpm validate-contracts && pnpm lint && pnpm test && pnpm build` 全退出码 `0`；<br>2. `backend` 下 `CGO_ENABLED=0 go test ./...` 全通过；<br>3. Docker `build` stage 构建烟测通过（或环境不可用时诚实记为未验证）。 |
| **PR 1 / `P2-T165`** | 拆分 `schema.gen.go`（KDoc 与 10 份服务端 Schema 分离）+ 解除 `backend/internal/transfer` 对 `coreapi`/`oapi-codegen/nullable` 的反向依赖 | 1. `backend/internal/transfer`（除 `source/`）零引用 `coreapi` 与 `oapi-codegen/nullable`；<br>2. `backend/internal/kdoc/schema.gen.go` 仅含 KDoc V1；<br>3. DocFabric 全部门禁与 `core:integration` 通过。 |
| **PR 2 / `P2-T166`** | 建立 `pkg/go.mod` 并同步全仓工程链条（`go.work`/`Dockerfile`/`toolchain.mjs`/`api-codegen.mjs`/`ci.yml`）；迁移 `pkg/kdoc`；实现 `ExtractIndex`（逐块/双链/全资产）与 `ApplyBlockOps`（自由块容器递归 + 壳节点保护）；`backend/internal/search` 复用 `pkg/kdoc` | 1. `cd pkg && CGO_ENABLED=0 go test ./...` 全通过；<br>2. `pkg/go.mod` 零 DB/S3/HTTP/`coreapi` 依赖；<br>3. Docker 构建与 CI `checks` 覆盖 `pkg/`，全仓测试与契约校验通过。 |
| **PR 3 / `P2-T167`** | 迁移纯 Go `pkg/transfer`（含 `markdown`/`docx`/`typst`/`epub`/`nativepkg`，保留 `ExportBundle` 与 `MermaidResolver`）；`transfer/source` 留 `backend`；扩展 `markdown` 支持 `BlockIDFilter` 与 `kdoc://doc|asset` 双向映射；修复 `typst` `FontPaths[]`/`PackageCacheDir`/跨平台 `sandboxEnv` | 1. 纯内存/临时目录单测（无 Docker）跑通 `MD/DOCX → KDoc → DOCX/PDF/MD/EPUB/.dfpkg` 闭环及 `kdoc://` 往返；<br>2. Typst 支持离线 `mitex` 目录与多字体目录；<br>3. 服务端通过 Adapter 回接，原有导入导出集成测试全通过。 |
| **PR 4 / `P2-T168`** | 前端 SDK 独立打包（`files`、展平 CSS + KaTeX 字体、`pack:editor-sdk`、可选单包 Bundle）；图片协议白名单（`allowLoopbackHttp`/`allowedImageSchemes`）；`KdocEditorHandle`（`replaceDocument` 含 `emitUpdate:false` 与按块保选区、`scrollToBlock`、`ignoredShortcuts` + `onHostShortcut`）；`@docfabric/kdoc-diff` 块级可视化合并与 `mergeKdocDiff` | 1. 仓库外空白 Vite + React 项目仅安装打包产物即可零报错渲染 `KdocEditor` 与 `KdocDiffView`；<br>2. 实测 `replaceDocument(..., { addToHistory: true })` 后 `Cmd+Z` 完整回退，`emitUpdate: false` 不触发 `onChange`；<br>3. 实测 `allowLoopbackHttp`/自定义协议图片正常显示且 `javascript:` 被拦截；<br>4. 实测 `kdoc-diff` `merge` 模式逐块选择后输出的 `KDocDocument` 通过 V1 校验。 |
