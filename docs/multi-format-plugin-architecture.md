# Guta 多格式知识库与插件化架构设计

> 本文档固化了 2026-12-22 架构评审（Q1–Q21）定稿的多格式文档、自研画板/PDF 插件集成与开放扩展位设计，并已对齐 [ADR-0006](./adr/0006-format-agnostic-nodes-and-objects.md) 的格式无关 **Node Envelope** v3 与统一 **Object** 存储模型。领域术语以 [GLOSSARY.md](../GLOSSARY.md) 为准，关键取舍见 [docs/adr/](./adr/)（`0002`–`0006`）。MVP 阶段既有底座设计见 [architecture-and-design.md](./architecture-and-design.md)。

## 1. 背景、现状诊断与演进目标

### 1.1 目标

将 Guta 从「单一 KDoc 结构化笔记桌面客户端」演进为「支持 KDoc、原生 Markdown、自研 **Drawing**、PDF、Office 等多类知识文档、且按 **Document Type** 路由至对应 **Document Plugin** 打开」的本地优先知识库，同时坚持：

- **纯 Go（`CGO_ENABLED=0`）单二进制**与跨平台抽象；
- **复用现有高质量底座**（`mygo://` Range 流式协议、单主 `ui.WebView` 混合 UI、SQLite FTS5、`fsnotify` 与 WebDAV 三向同步状态机）；
- **一等知识公民**：所有受支持的 **Document Type** 均共享目录树、**Page-as-Folder**、标签、`[[` 双链目标能力、FTS5 全文检索与 AI / MCP 可读能力。

### 1.2 现状诊断（6 处结构性硬限制）

实代码核查确认当前 MVP 底座强绑定 KDoc V1 单一格式：

| 限制维度 | 代码现状位置 | 具体限制 |
| :--- | :--- | :--- |
| **节点模型与文件格式** | `internal/vault/node.go`、`internal/vault/index.go`、`internal/app/import.go`、`internal/vault/drawings.go` | `NodeKind` 仅有 `folder` / `document`；`normalizeNodeForIndex` 强制所有文档携带非空且通过 KDoc V1 校验的 `kdoc`；`.docx`/`.md` 只能在导入时有损转为 KDoc；导入的画板快照存放在**不同步**的 `.vault/cache/drawings/`。 |
| **资产体积与类型白名单** | `internal/vault/assets.go`、`internal/vault/sync_ops.go` | `MaxAssetBytes = 16 << 20`（16MB 硬上限）；`lookupAssetRecordLocked` 与 `ImportAsset` 仅接受 `png/jpg/webp/gif/svg` 5 种扩展名，PDF/DOCX/PPTX 无法通过索引重建或 WebDAV 拉取落盘。 |
| **WebDAV 同步、冲突与 GC** | `internal/websync/engine.go`、`internal/vault/gc.go` | `uploadReferencedAssets` / `downloadReferencedAssets`（调用 `nativepkg.InspectReferences`）与 `ScanAssetReferences` 均只解析 `node.Kdoc`；非 KDoc 正文资产与 **Sidecar Asset** 会漏同步或被误 GC；`downloadReferencedAssets` 全量读入内存；冲突合并仅支持 `kdoc-diff`。 |
| **Tab 与 WebView 宿主** | `internal/desktop/tabs.go`、`internal/desktop/editor_runtime.go`、`frontend/src/editorApp.ts` | `TabViewMode` 仅有 `editor` / `diff`；`ActiveDocument` 与 `EditorBuffer` 直接绑定 `Kdoc` JSON；前端直接挂载 `KdocEditor`，没有按 **Document Type** 路由的插件注册表与通用宿主契约。 |
| **检索与 MCP / AI** | `internal/vault/index.go`、`internal/mcp/tools_read.go` | `buildDocumentIndex` 仅调用 `kdoc.ExtractIndex`；`doc_read`、`doc_patch_blocks` 假设目标均为 KDoc 块文档，非 KDoc 文档无文本抽取与局部读取能力。 |
| **Office 预览与渲染** | `internal/desktop/protocol.go`、项目构建约束 | 在坚持 `CGO_ENABLED=0` 轻量单二进制前提下，内置高保真 DOCX / PPTX 编辑或预览成本极高；首期**搁置 Office 内置预览**，但需为未来 WASM / 第三方插件预留协议边界。 |

---

## 2. Vault 存储与格式无关节点信封 v3 契约

遵循 [ADR-0006](./adr/0006-format-agnostic-nodes-and-objects.md)，采用「纯结构 **Node Envelope** + 统一不可变 **Object**」架构。

### 2.1 `vault.json` 与目录拓扑

- `vault.json` 为 `schema_version: 3`（不再包含 `kdoc_schema_version`，仅接受 v3，不兼容旧 v1/v2 **Vault**）。
- **统一信封文件名 `nodes/<id>.json`**：**Folder** 与全部文档 **Node** 同构，不再携带 `.kdoc.json` 后缀。
- **WebDAV 远端目录拓扑**：统一为 `{vault.json, nodes/, objects/}`；`.vault/` 仅存本机派生索引与运行时状态，不同步。

### 2.2 信封 v3 JSON 结构示例

所有 **Node** 共享外层通用元数据（`id`、`kind`、`doc_type`、`title`、`parent_id`、`sort_order`、`tags`、`rev`、`created_at`、`updated_at`、`deleted_at`、`deleted_batch_id`、`content_hash`）。`kind: "folder"` 时无正文载荷；`kind: "document"` 统一将正文与副产物落盘 `objects/<sha[:2]>/<sha>.<ext>`，信封内仅持有开放 `doc_type`、`payload`、`sidecars`（`map[string]ObjectRef`）与不透明 `meta`（`map[string]any`）：

```json
{
  "id": "01JNODE...",
  "kind": "document",
  "doc_type": "kdoc",
  "title": "系统架构笔记",
  "parent_id": null,
  "sort_order": 1000,
  "tags": ["arch"],
  "rev": 5,
  "created_at": "2026-12-22T04:00:00Z",
  "updated_at": "2026-12-22T04:30:00Z",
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
  "sidecars": {
    "embedded_drawing/drw_01#2/schema": {
      "object_id": "bbb...",
      "mime_type": "application/json",
      "byte_size": 842,
      "meta": { "title": "同步状态机", "width_px": 1200, "height_px": 720 }
    },
    "embedded_drawing/drw_01#2/svg": {
      "object_id": "ccc...",
      "mime_type": "image/svg+xml",
      "byte_size": 2104
    },
    "embedded_drawing/drw_01#2/png": {
      "object_id": "ddd...",
      "mime_type": "image/png",
      "byte_size": 8192
    }
  }
}
```

其他内置 `doc_type` 的载荷与副产物如下（正文均落盘 `objects/<sha[:2]>/<sha>.<ext>`，信封本身保持极轻）：

```json
// doc_type: "markdown"
{
  "doc_type": "markdown",
  "content_hash": "sha256:<payload.object_id>",
  "payload": {
    "object_id": "<64-hex-sha256>",
    "filename": "notes.md",
    "mime_type": "text/markdown",
    "byte_size": 12480
  }
}

// doc_type: "drawing"
{
  "doc_type": "drawing",
  "content_hash": "sha256:<payload.object_id>",
  "payload": {
    "object_id": "<64-hex-sha256>",
    "filename": "architecture.drawing.json",
    "mime_type": "application/vnd.drawing-board.view+json",
    "byte_size": 34800
  },
  "sidecars": {
    "preview_svg": {
      "object_id": "<64-hex-sha256>",
      "mime_type": "image/svg+xml",
      "byte_size": 4096
    },
    "preview_png": {
      "object_id": "<64-hex-sha256>",
      "mime_type": "image/png",
      "byte_size": 16384
    }
  },
  "meta": { "width_px": 1200, "height_px": 720 }
}

// doc_type: "file"（PDF / DOCX / PPTX / 其他通用文件）
{
  "doc_type": "file",
  "content_hash": "sha256:<payload.object_id>",
  "payload": {
    "object_id": "<64-hex-sha256>",
    "filename": "design-paper.pdf",
    "mime_type": "application/pdf",
    "byte_size": 18432000
  },
  "sidecars": {
    "annotations": {
      "object_id": "<64-hex-sha256>",
      "mime_type": "application/json",
      "byte_size": 2048
    }
  }
}
```

> 说明：
> - **统一哈希契约**：所有文档类型的 `content_hash` 统一为 `"sha256:" + payload.object_id`（`kdoc` 写入前做 canonical JSON 序列化）；`sidecars` 变更不改变 `content_hash`，但仍会因整信封 `file_sha256` 变化而触发 WebDAV 同步。
> - **`payload` 与 `sidecars` 中引用的 `object_id` 均存纯 64 位小写 SHA-256（无扩展名）**。
> - `sidecars["annotations"]` 作为 PDF 独立 **Sidecar Object**（`PdfData` JSON）与未来扩展批注数据的统一键名；未知 `doc_type` 无损透传 `payload`/`sidecars`/`meta`，打开时回退到通用占位插件。

### 2.3 `Node.ReferencedObjectIDs()` 统一对象引用契约

在 `internal/vault` 为 `*Node` 提供统一的对象引用聚合方法 `ReferencedObjectIDs() []string`（去重排序，仅返回规范化 64 位 SHA-256）：

1. 若 `node.Payload != nil`：加入 `node.Payload.ObjectID`；
2. 若 `node.Sidecars` 非空：遍历所有条目加入 `ref.ObjectID`（含 `annotations`、`preview_svg`、`preview_png`、`embedded_drawing/<id>#<ver>/schema|svg|png` 及未知类型自定义 sidecar）；
3. 已注册文档类型适配器从 `payload` 正文提取出的内嵌对象 ID（例如 `kdoc` 的图片/附件与 `markdown` 的 `kdoc://asset/<sha256>` / `mygo://asset/<sha256>`）。

WebDAV 上传/下载与 `ScanObjectReferences` 必须统一调用该方法；若适配器声明 `HasInlineObjectRefs == true`（`kdoc`/`markdown` 默认 `true`）且 `payload` 本地不存在或不可读，GC 必须置 `Unsafe = true` 并拒绝删除任何对象。

### 2.4 `objects/` 存储层升级

- **体积上限**：默认 `MaxObjectBytes` 从 `16MB` 放宽至 **`256MB`**（可通过 Vault 配置项调整），防止大 PDF / PPTX 导入或同步被拦截。
- **格式与 MIME 通用化**：
  - 图片上传入口（`StoreObject`）仍保留严格图片格式校验，防止编辑器内误传非图资源；
  - 通用对象写入接口（`StoreBlobObject` / `StoreImportedObject`）接受任意安全扩展名（`^[a-z0-9]{1,12}$`）与规范化 MIME 类型；
  - `lookupObjectRecordLocked` 与 `sync_ops.go` 的 `ImportObject` 识别 `.pdf`、`.docx`、`.pptx`、`.md`、`.json`、`.svg`、`.png` 等全部安全后缀并推断 `media_type`。
- **流式 I/O**：提供基于 `io.Reader` / `io.WriteSeeker` 的流式写入与读取接口（边写临时文件边计算 SHA-256 与落盘，成功后原子 `rename`），避免将数百 MB **Object** 全量加载进 Go 堆内存；`mygo://asset/<sha256>` 协议层（`internal/desktop/protocol.go`）继续使用 `http.ServeContent` 支持 Range 流式分片读取。

---

## 3. WebDAV 大文件同步、按需懒下载、分级冲突与安全 GC

### 3.1 同步拓扑、流式传输与 `Lazy Object Fetch`

- **拓扑**：统一同步 `{vault.json, nodes/, objects/}`；节点信封同步逻辑保持三向 ETag + 双层哈希（`content_hash` / `file_sha256`）矩阵不变；冲突暂存文件命名为 `<node>.remote.<ts>.json`。
- **WebDAV 流式上传与下载**：`internal/websync` 的 `PUT` / `GET` 针对 `objects/` 路径支持流式文件句柄上传与下载（先落临时文件校验 SHA-256 后原子 `rename`），避免大文件内存峰值。
- **`Lazy Object Fetch` 策略**：
  - **节点信封**：每次同步始终全量发现与拉取；
  - **`kdoc` 与 `markdown` 的 `payload`**（以及任何声明 `HasInlineObjectRefs == true` 的适配器 `payload`）：默认**全量拉取**（包括冲突暂存阶段），不走 **Lazy Object Fetch**；
  - **其他小体积对象**（默认阈值 **`<= 5MB`**，含图片、画板 ViewSchema 与快照、PDF 批注 **Sidecar Object**）：随所属 **Node** 自动热拉取；
  - **大体积对象**（`> 5MB`，主要是大型 PDF / PPTX / DOCX）：默认**不随后台同步自动下载**，本地索引 `remote_objects` 表记录其“仅远端可用”状态；用户打开对应 **Node** 时由宿主按需流式下载并缓存至 `objects/`（带进度与可取消支持），设置页同时提供「**同步全部离线副本**」开关供重度离线设备使用。
- **`BlobCipher` 演进注记**：当前 `vault.BlobCipher` 接口为整块 `[]byte -> []byte`。首期仍为 `NoopCipher`，文件读写接口需先改造为支持流式路径；待未来 Phase 2 落地 E2EE 加密时，再扩展分块流式加解密接口以支撑大体积 PDF/PPTX。

### 3.2 按 Document Type 分级的 Conflict 处理矩阵

| Document Type | 冲突判定依据 | 合并 / 裁决方式 |
| :--- | :--- | :--- |
| **`kdoc`** | `file_sha256` 不同；区分仅元数据冲突 vs 正文 `content_hash` 冲突 | 保持现有 `@docfabric/kdoc-diff` 块级可视化合并 + 元数据逐字段选择（若内嵌画板 `sidecars` 版本冲突，按修订条目提供保留/采用/另存）。 |
| **`markdown`** | `payload.object_id` 不同 | 提供**文本 Diff 合并视图**，合并后写回新文本 **Object**、递增 **Revision** 并重新索引。 |
| **`drawing`** | `payload.object_id` 不同 | 展示**双端 SVG 并排视觉对比**（复用双方 `sidecars["preview_svg"]` 或实时渲染），提供三选一：**保留本地 / 采用远端 / 另存为新画板副本**。 |
| **`file`（PDF）** | 原文件 `payload.object_id` 与批注 `sidecars["annotations"]` 分别比对 | ① 若**仅** `sidecars["annotations"]` 不同（高频场景）：按批注/评论 ID 与更新时间尝试结构化合并，冲突条目可三选一；② 若原 PDF `payload.object_id` 不同：走二进制元信息对比 + 三选一（保留本地 / 采用远端 / 另存副本）。 |
| **`file`（DOCX/PPTX/其他）与未知 `doc_type`** | `payload.object_id` 不同 | **元信息对比**（文件名、大小、修改时间、SHA-256 摘要）+ 三选一（保留本地 / 采用远端 / 另存副本）。 |

> 另存副本策略：选择“另存副本”时保留本地原节点不变，基于远端 **Node Envelope** 与对应 **Object** 生成新 `node_id`（标题加冲突时间戳后缀）并清除冲突标记。

### 3.3 保守安全 GC

- `internal/vault/gc.go` 的 `ScanObjectReferences` 统一调用 `node.ReferencedObjectIDs()` 遍历所有未删与软删节点，并保留对 `.vault/conflicts/`、`.vault/proposals/` 的全量扫描与不可解析文件 `Unsafe` 熔断保护；对于声明 `HasInlineObjectRefs == true` 的节点（如 `kdoc`/`markdown`）若 `payload` 本地不可读则强制置 `Unsafe = true` 并拒绝删除任何对象。
- 避免将刚上传但尚未在本地节点引用的对象误删，继续沿用安全时间窗（默认 7 天）。

---

## 4. 单 WebView 统一文档插件宿主与开放协议预留

遵循 [ADR-0002](./adr/0002-reused-webview-plugin-host-with-iframe-boundary.md)，保持主窗口**单复用 `ui.WebView`**。

### 4.1 Go 宿主泛化契约（`internal/desktop`）

- **`TabInfo` 与 `TabViewMode` 泛化**：
  - `TabInfo` 新增 `DocType`、`MimeType`、`Filename`、`Payload`（`ObjectRef`）、`ObjectReady`（标识大对象是否已下载至本机）；
  - `TabViewMode` 从 `editor | diff` 扩展为 `view | conflict`（兼容现有 `editor` / `diff` 语义别名，避免一次性破坏既有测试）。
- **`ActiveNodePayload` 与 `PluginRuntime`**：
  - 泛化 `editor_runtime.go` 中的 `ActiveDocument` 与 `EditorBuffer`，支持携带任意 **Document Type** 的载荷描述符（`payload`、`sidecars`、`meta`、`kdoc` / `markdown_text` / `schema_json`、待定位锚点 `anchor` 如 `block_id` / `page_N` / `slide_N`）；
  - `Probe` / `Flush` 协议泛化为支持**结构化脏载荷**（`kdoc`、`markdown_text`、`drawing_bundle`、`pdf_annotations` 或无脏数据只读状态），切换 Tab、切换冲突视图、窗口失焦与关闭前均同步 Flush。
- **拖拽导入与外部打开路由**：拖入文件到窗口时由 Go 宿主统一接收（关闭各插件内置拖放拦截），按 §5 规则创建原格式一等 **Node**。

### 4.2 前端 `DocumentPluginHost` 与插件生命周期契约

在 `frontend/src/` 新增插件注册表与宿主编排层，按 `doc_type`（及 `file` 下的 `mime_type` / 扩展名）通过动态 `import()`（code-split）懒加载内置 **Document Plugin**：

```ts
export interface DocumentPlugin {
  readonly id: string;
  readonly match: (node: ActiveNodeDescriptor) => boolean;
  readonly capabilities: {
    readonly editable: boolean;
    readonly supportsConflictMerge: boolean;
    readonly supportsAnchorJump: boolean;
  };
  mount(container: HTMLElement, host: PluginHostContext): Promise<DocumentPluginInstance>;
}

export interface DocumentPluginInstance {
  load(payload: ActiveNodePayload): Promise<void>;
  probeDirty(): PluginDirtySnapshot;
  flush(): Promise<PluginFlushPayload | null>;
  ackSaved(ack: SaveAckPayload): void;
  getViewState(): Record<string, unknown>; // 如 scrollTop / page / zoom / mode
  scrollToAnchor?(anchor: string): boolean;
  renderConflict?(payload: ConflictPayload): Promise<void>;
  getConflictResult?(): ConflictMergeResult | null;
  unmount(): void;
}
```

- **宿主统一服务（`PluginHostContext`）**：主题变量、Locale（`zh-CN` / `en-US`）、宿主快捷键路由（`Mod-p`、`Mod-s`、`Mod-w`、`Mod-t`、`Mod-Shift-f`）、资产流 URL 解析（`mygo://asset/<sha256>`）、资产上传桥接、双链检索与跳转。
- **状态与内存**：切换不同插件时先 `flush()` + 记录 `getViewState()`，再按需 `unmount()` 旧插件实例（可保留轻量视图状态缓存以恢复滚动位置与页码）。

### 4.3 开放协议骨架预留（`mygo://plugin/`、`mygo://font/` 与受限 `iframe`）

首期不打包任何重型第三方 WASM，但在基础设施层一次留好干净接缝：

- **`mygo://plugin/<plugin_id>/<path>`**（`internal/desktop/protocol.go`）：从本机应用支持目录 `plugins/<plugin_id>/` 只读流式托管未来按需下载的本地插件包，校验路径防穿越并设置正确 MIME 与 `X-Content-Type-Options: nosniff`。
- **`mygo://font/<font_id>`**：按安全白名单向运行在隔离 `iframe` 中的 WASM 插件按需供给本机/自带中文字体，解决沙箱内中文渲染缺字问题。
- **受限 `iframe` 插件适配器**（`frontend/src/plugins/iframeAdapter.ts` 骨架）：使用 `sandbox="allow-scripts allow-same-origin"`（按插件清单最小权限声明），通过 `?host=parent` 与 `postMessage` 实现标准消息信封（`ready`、`open`、`dirty`、`save`、`error`、`shortcut`、`resize`）。

### 4.4 附录：`storytold`（ArtCraft 套件）WASM Office 调研结论

2026-12-22 对 `https://github.com/storytold` 组织（`wordcraft` / `deckcraft` / `gridcraft` / `pdfcraft` / `craft-libs`）的调研结论：

- **高度契合点**：Apache-2.0 / MIT 双许可；纯 Rust 编译为 `wasm32-unknown-unknown` 静态 Web 包（`egui`/`eframe`，WebGPU + WebGL2 兜底）；静态托管**不强制依赖 `SharedArrayBuffer` / COOP-COEP**，可直接由 `mygo://plugin/` 托管；各项目正在推进 `?host=parent` `postMessage` 桥接（`:ready` / `:open` / `:save` / `:dirty` / `:failed`），与上述 `iframe` 适配器语义天然一致。
- **暂缓接入的 4 个现实门槛（Beta 期）**：
  1. **中文 "Tofu" 豆腐块**：官方 WASM 包为压体积（`< 24 MiB`）默认仅带拉丁 + Emoji 字体，待其 font manifest / `addFont` 宿主注字接口成熟后方可对接 `mygo://font/`；
  2. **包体积**：Word / Deck / Grid 三包合计约 50–70MB，不应打进 Guta 主二进制，只适合按需下载为本地可选插件包；
  3. **WKWebView 细节**：`egui` Canvas 在 macOS WKWebView 下的中文 IME 候选框、剪贴板与快捷键透传需真机验证；
  4. **排版覆盖度**：复杂 PPTX 母版/动画与 Word 嵌入字体（`.odttf`）仍在迭代中。

---

## 5. 官方内置插件与文件收纳规格

### 5.1 KDoc 插件（`doc_type: "kdoc"`）

- 继续复用 `@docfabric/kdoc-editor-bundle`（含现有内联 AI 写作与全文 AI 操作、`kdoc-diff`、`[[` 双链选择器）。
- **激活内嵌画板 `drawingBlock`**：
  - 解除 `frontend/src/editorConfig.ts` 中 `GUTA_EXCLUDED_INSERT_KINDS = ["drawingBlock"]` 的屏蔽；
  - 参考 DocFabric 的 `DrawingBoardModal.tsx`，接通 `KdocPreviewHost.drawings.openDrawingEditor`；
  - 保存画板时产出 `ViewSchema v1` JSON、SVG 与 PNG 快照，全部内容寻址写入 `objects/` 并更新宿主 KDoc 节点信封上的 `sidecars["embedded_drawing/<drawingId>#<version>/schema|svg|png"]`（`title`/`width_px`/`height_px` 存于 `/schema` 条目的 `meta`；AST 本身维持标准 KDoc V1 节点结构，兼容 `.dfpkg` 往返）；
  - `mygo://drawing/<drawingId>/<version>` 优先从活跃 **Node Envelope** 的 `sidecars` 解析同步对象，向后回退读取 `.vault/cache/drawings/` 中的历史只读缓存；
  - 提供一键「**另存为独立画板节点**」操作。

### 5.2 自研画板插件（`doc_type: "drawing"`）

- 集成 `/Users/xiaogang/github/jacktea/drawing-board` 的 `@drawing-board/designer`（`<drawing-board-designer>` Web Component，基于 `@antv/x6`，持久化格式为 `ViewSchema v1` JSON）。
- **双栖复用**：目录树独立 **Drawing** 节点与 KDoc **Embedded Drawing** 共用同一份打包组件与 Go 侧校验/抽取逻辑。
- **Go 侧校验与全文抽取**：直接复用已依赖的 `DocFabric/pkg/transfer/drawing.go` 中的 `ValidateDrawingSchema`、`ValidateDrawingSVG`、`ExtractSVGDimensions` 与 `ExtractDrawingText`（纯 Go，零额外依赖）。
- **保存闭环**：编辑变更经防抖/关闭提交调用 `prepareViewSchema()`、`toSvg({ preserveDimensions: true })` 与 `svgToPngBlob()`，写入 `objects/` 后更新信封 `payload`、`sidecars["preview_svg"]`、`sidecars["preview_png"]`、`meta["width_px"]` / `meta["height_px"]` 与 `content_hash`，触发同步与全文重建索引。

### 5.3 原生 Markdown 插件（`doc_type: "markdown"`）

- 遵循 [ADR-0004](./adr/0004-dual-track-kdoc-and-native-markdown.md)，采用 **CodeMirror 6** 构建「**源码优先 + 分屏实时预览 + 纯阅读态**」三态切换编辑器。
- 字节级保留用户原始 `.md` 内容（不擅自重排缩进、Frontmatter 或空行）。
- 接入 Guta 的 `[[` 双链补全（写入 `kdoc://doc/<node_id>` 标准链接或可解析双链语法）与图片粘贴/拖入自动上传存 `objects/`（插入 `kdoc://asset/<sha256>`，预览态通过 `mygo://asset/<sha256>` 渲染）。
- 冲突时呈现文本 Diff 合并视图。

### 5.4 自研 PDF 阅读与批注插件（`doc_type: "file"`, `mime_type: "application/pdf"`）

- 遵循 [ADR-0003](./adr/0003-sidecar-pdf-annotations-and-offscreen-extraction.md)，集成 `/Users/xiaogang/github/jacktea/pdf-viewer` 的 `@jacktea/pdf-viewer-component`（`<pdf-viewer>`，MIT 协议）与 `@jacktea/pdf-viewer-core`。
- **首期功能开关**：
  - 开启：阅读、高亮/下划线/删除线/绘制/图形/文字批注、评论线程、大纲、缩略图、文档信息、缩放/旋转、暗色/亮色主题、中文本地化（`zh-CN`）；
  - 关闭：`pageEditing: false`（删页/重排）、`watermarks: false`（水印）、`dragAndDrop: false`（交由 Guta 统一接管文件拖放）、禁用内置 `localStorage` 自动读写；**首期不加载 `pdf_tools_bg.wasm`**。
- **离线资源加载**：通过 `setPdfJsResources(...)` 将 `workerSrc`（`pdf.worker.min.mjs`）、`cMapUrl`（含中文 `Adobe-GB1-UCS2.bcmap`）与 `standardFontDataUrl` 指向 `mygo://localhost/...` 本地静态资源，PDF 本体通过 `mygo://asset/<sha256>` 流式加载（支持 Range）。
- **批注 Sidecar 同步**：监听批注/评论变更事件，防抖调用 `viewer.exportData()` 产出 `PdfData` JSON 存入 `objects/` 并更新节点信封 `sidecars["annotations"]`（不改写原 PDF 二进制）；打开 PDF 时若存在 `sidecars["annotations"]` 则下载后调用 `viewer.importData(data)` 恢复。
- **跳转定位**：支持通过 `viewer.setPage(n)` 响应全文检索命中与双链锚点 `#page_N`。
- **离屏中文全文抽取**：复用 `cmd/guta/main.go` 既有的隐藏离屏 WebView 基础设施，调用 `createHeadlessViewer()` + `getDocumentModel()`（配合相同 `setPdfJsResources` 配置）按页抽取确定性中文文本回传 Go 侧写入 `fts_blocks`（`page_1`..`page_N`）；纯扫描图片型 PDF 首期不做 OCR，仅索引标题/标签并提示无文本层。

### 5.5 通用文件收纳与外部编辑回写（`doc_type: "file"`，含 DOCX / PPTX）

- **默认收纳规则**：拖入或「添加文件」时，默认按原格式创建一等 **Node** 并完整存入 `objects/`（`.md` 创建 `markdown` 节点，`.drawing.json` 校验后创建 `drawing` 节点，`.pdf` / `.docx` / `.pptx` / 其他文件创建 `file` 节点）；菜单中同时保留显式的「**导入并转为 KDoc**（`.md` / `.docx` / `.dfpkg`）」能力。
- **DOCX / PPTX 首期策略**：内置高保真预览**暂缓**（见 §4.4）；提供清晰的卡片视图（文件元信息、大小、已提取文本摘要、操作按钮）：
  - **用系统默认应用打开（External Edit Copy 闭环）**：将 **Object** 拷出至 `.vault/cache/ext-edit/<node_id>/<filename>` 并调用跨平台系统打开命令（`internal/platform/openurl.go` 扩展支持本地文件路径）；使用 `fsnotify` 监听该临时副本——检测到外部保存且 SHA-256 变化时，提示用户一键「同步回写至知识库」（存入新 **Object**、更新 `payload.object_id`、递增 **Revision**、触发 WebDAV 同步与重新索引）；
  - **手动替换原文件 / 导出原文件 / 一键转为 KDoc**。
- **纯 Go 文本抽取**：
  - DOCX：复用 `DocFabric/pkg/transfer/docx` 纯 Go 解析器按章节段落抽取文本；
  - PPTX：基于 Go 标准库 `archive/zip` + `encoding/xml` 解析 `ppt/slides/slide*.xml` 与 `ppt/notesSlides/notesSlide*.xml`，按幻灯片（`slide_N`）抽取正文与演讲者备注。

---

## 6. 统一分片检索（FTS5）、双链与 MCP / AI 契约

### 6.1 `doc_blocks` / `fts_blocks` 分片入库规范

复用 `internal/vault/sqlite.go` 现有 `doc_blocks` 与 `fts_blocks` 表（`indexed_docs` 含 `doc_type`、`mime_type`、`object_ready`、`extraction_object_id`，对象索引表为 `objects` / `remote_objects` / `object_refs`）：

| Document Type | 分片策略（`block_id` 格式） | 文本抽取实现 |
| :--- | :--- | :--- |
| **`kdoc`** | 现有 KDoc 块 ID | `kdoc.ExtractIndex` |
| **`markdown`** | 标题/段落章节锚点（如 `sec_<n>` / 行号范围） | Go 侧 Markdown 轻量解析（顺带提取 `kdoc://doc/`、`kdoc://asset/` 引用） |
| **`drawing`** | `drawing_text`（或按图元分组） | Go 侧直接复用 `transfer.ExtractDrawingText` |
| **`file`（PDF）** | `page_<1..N>`（正文）与 `pdf_comment_<id>`（批注评论，记录所属页码） | 隐藏离屏 WebView `createHeadlessViewer().getDocumentModel()` + Go 侧解析 `PdfData` 批注 JSON |
| **`file`（DOCX）** | `sec_<n>` / 段落组 | Go 侧复用 `pkg/transfer/docx` |
| **`file`（PPTX）** | `slide_<1..N>`（含备注） | Go 侧纯 Go OOXML 解析 |

- 所有 **Node** 均可作为 `[[` 双链目标（`documentLink` mark 或 Markdown `kdoc://doc/<node_id>[#<anchor>]`）。
- 异步队列保护：大文件与 PDF 离屏抽取走后台异步任务队列（去重、可取消、失败不阻塞打开或同步）。

### 6.2 MCP 工具向后兼容扩展与 AI 侧栏边界

沿用现有工具命名空间，向后兼容扩展：

| 工具 | 扩展行为 |
| :--- | :--- |
| `vault_list_tree` | 返回项新增 `doc_type`、`mime_type`、`byte_size`、`object_ready`（含 `payload`/`sidecars`/`meta`）。 |
| `vault_search` | 返回项新增 `doc_type`、`mime_type` 与精准分片锚点（`page_N`、`slide_N`、`sec_N`、`pdf_comment_<id>`、`drawing_text`）。 |
| `doc_read` | 自动按 `doc_type` 分派：`kdoc` 保持原逻辑；`markdown` 返回原始文本或按章节切片；`drawing` 返回提取文本及可选 `view_schema_json`；`file`（PDF/DOCX/PPTX）返回已入库的分片纯文本，支持 `block_ids` / `page_range` 局部读取（PDF 可附批注评论）。 |
| `doc_create` | 新增可选 `doc_type`（默认 `kdoc`，支持 `markdown`）；通用二进制导入走 `doc_import`。 |
| `doc_patch_blocks` | 严格限定 `doc_type == "kdoc"`；对其他类型返回明确能力不支持错误。 |
| `doc_update_text`（新增） | 面向 `doc_type == "markdown"` 的文本级修订工具，带 `base_rev` 校验，默认 `mode="propose"` 走文本 Diff 审阅。 |
| `doc_import` | 新增 `preserve_format`（默认 `true` 收纳为原格式一等 **Node**，`false` 则保留旧行为转为 KDoc）。 |

- **画板与二进制文件**：首期通过 MCP 仅提供**只读读取**（明确返回能力不支持错误码；后续画板写操作可对接 `drawing-board` 自身的 `Proposal` 模型）。

---

## 7. 上游仓库最小改动与 Vendor 同步清单

遵循 [ADR-0005](./adr/0005-vendor-tarballs-for-inhouse-frontend-components.md)，三大自研前端组件统一以离线 `.tgz` 同步进 `frontend/vendor/`。

### 7.1 `drawing-board`（`/Users/xiaogang/github/jacktea/drawing-board`）

- 现状 `@drawing-board/designer` 已支持编译产物打包并带有 `dist/designer.js`、`dist/svg.js`、`dist/v2-layout.js` 及 5 个布局 DedicatedWorker（参考 DocFabric 的 `scripts/sync-drawing-board-tarball.mjs`）。
- 在 Guta 新增 `scripts/sync-drawing-board-tarball.mjs`（构建、打包、检查无 raw `src/` 与 Worker 完整、同步至 `frontend/vendor/`），**无需大改上游源码**。

### 7.2 `pdf-viewer`（`/Users/xiaogang/github/jacktea/pdf-viewer`）

需在上游仓库补齐以下 3 项最小改动（第 4 项为后续启用页面编辑时的备忘）：

1. **禁用 `localStorage` 自动持久化开关**：在配置中新增持久化策略选项（如 `persistence?: "localStorage" | "none"`，默认 `"localStorage"` 保持向后兼容），为 `"none"` 时跳过 `annotation-coordinator.ts` 的 `persistAnnotations` / `persistComments` / `restorePersistedData` 与 `comment-thread-service.ts` 的 `localStorage` 读写，交由 Guta 宿主统一接管 Sidecar 保存与恢复；
2. **宿主快捷键透传**：新增类似 `KdocEditor` 的 `ignoredShortcuts?: readonly string[]` 与 `onHostShortcut?: (shortcut: string, event: KeyboardEvent) => void`，确保焦点位于 `<pdf-viewer>` Shadow DOM 内时 `Mod-p`、`Mod-s`、`Mod-w`、`Mod-t`、`Mod-Shift-f` 稳定回传 Go 宿主；
3. **离线 `.tgz` 打包脚本**：处理 `@jacktea/pdf-viewer-component` 对 `"@jacktea/pdf-viewer-core": "workspace:*"` 的引用替换（打包时改写为精确版本或产出可独立离线安装的 `.tgz` / 组合包），并验证 `dist/pdf.worker.min.mjs`、中文 `cmaps` 与 `standard_fonts` 完整可用；
4. **备忘（首期不触发）**：若未来开启 `pageEditing` / `watermarks`，需对齐 `packages/core/src/pdf-tools/wasm-url.ts`（引用 `./pkg/pdf_tools_bg.wasm`）与 `packages/core/package.json`（拷贝至 `dist/pdf_tools_bg.wasm`）的路径差异。

---

## 8. 开发前优先验证的技术尖刺（Spikes）与 4 阶段演进路线

### 8.1 优先验证的技术尖刺

1. **`@drawing-board/designer` DedicatedWorker 兼容性**：验证其 5 个布局 DedicatedWorker 在 macOS WKWebView `mygo://localhost/assets/*-worker-*.js` 协议下的加载、MIME 类型与同源策略表现。
2. **`@jacktea/pdf-viewer-component` 离线资源与 Shadow DOM 快捷键**：验证 `setPdfJsResources` 指向 `mygo://localhost/...` 离线 Worker / 中文 CMap（`Adobe-GB1-UCS2.bcmap`）/ 标准字体，以及 `mygo://asset/<sha256>` Range 请求渲染大 PDF、离屏 `createHeadlessViewer().getDocumentModel()` 中文抽取准确性与 Shadow DOM 快捷键透传。
3. **大文件流式 I/O 与 `BlobCipher` 演进**：验证数百 MB 文件通过流式写入 `objects/`、WebDAV 流式上传/下载与 `Lazy Object Fetch` 的内存占用峰值，并设计未来分块流式 `BlobCipher` 接口兼容点。

### 8.2 4 阶段演进路线

对应 `.scratch/multi-format-plugins/` 下的 12 份里程碑任务单：

| 阶段 | 目标 | 任务单 |
| :--- | :--- | :--- |
| **Phase 1** | 多类型底座、流式资产、WebDAV 懒下载/分级冲突/GC、分片检索/MCP、原格式文件收纳与外部编辑回写、单 WebView 插件宿主与开放协议骨架 | `01`–`05` |
| **Phase 2** | 自研画板 `@drawing-board/designer` 离线同步、Worker 尖刺验证、独立画板节点 + KDoc 内嵌 `drawingBlock` 双栖集成与双端 SVG 冲突对比 | `06`–`07` |
| **Phase 3** | 原生 Markdown 插件（CodeMirror 6 + 文本 Diff）、`pdf-viewer` 上游最小适配与 `.tgz` 打包、PDF 阅读批注 Sidecar 同步、离屏中文逐页抽取与批注索引 | `08`–`11` |
| **Phase 4（搁置）** | 持续评估 `storytold` WASM Office 插件（WordCraft / DeckCraft / GridCraft）与 `mygo://font/` 汉字注字成熟度，择机按需下载接入 | `12` |
