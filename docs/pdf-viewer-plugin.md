# PDF Document Plugin 实现与验证记录

Ticket 10：自研 PDF 插件集成与 Sidecar 批注同步。实现遵循
[ADR-0003](./adr/0003-sidecar-pdf-annotations-and-offscreen-extraction.md) 与
[架构文档 §5.4](./multi-format-plugin-architecture.md#54-自研-pdf-阅读与批注插件doc_type-file-mime_type-applicationpdf)。

## 实现摘要

- **懒加载内置插件**：`frontend/src/plugins/pdfPlugin.ts` 注册为内置 `pdf`
  Document Plugin，匹配 `doc_type == "file" && mime_type == "application/pdf"`，
  由 `registry.ts` 通过动态 `import()` 按需加载（Vite 输出独立 chunk）。
- **首期配置**：`persistence: "none"`、`features.pageEditing/watermarks/dragAndDrop = false`，
  开启阅读、批注、评论、大纲、缩略图、文档信息、缩放/旋转与主题联动，固定
  `locale: "zh-CN"`；`ignoredShortcuts` 透传宿主快捷键到
  `HostBridge.OnHostShortcut`。普通阅读/批注流程不加载 `pdf_tools_bg.wasm`。
- **离线 PDF.js 资源**：`setPdfJsResources({ workerSrc, cMapUrl, standardFontDataUrl })`
  指向 `mygo://localhost/pdfjs/...`。`frontend/scripts/copy-pdfjs-assets.mjs`
  在 `pnpm build` 后从 vendored `@jacktea/pdf-viewer-component` dist 复制
  `pdf.worker.min.mjs`、`cmaps/`（含 `Adobe-GB1-UCS2.bcmap`）与 `standard_fonts/`
  到 `frontend/dist/pdfjs/`，由 `frontend/embed.go` 嵌入并由 `internal/desktop/protocol.go`
  的 `/pdfjs/` 静态路由（显式 MIME + `nosniff` + 防穿越）离线提供。
- **Range 流式加载**：原始 PDF 通过 `mygo://asset/<sha256>` 加载，协议层
  `http.ServeContent` 支持 `Range`/`206 Partial Content`。大 PDF 未下载时，
  `DocumentPluginHost` 的 Lazy Object Fetch 视图与 PDF 插件自身的
  `FetchNodeObject`/`GetObjectFetchStatus`/`CancelNodeObjectFetch` 进度/等待/取消路径
  在加载前完成拉取。
- **Sidecar 批注同步**：监听批注/评论事件后置脏并防抖调用
  `viewer.exportData()`，dirty probe 同时提供同步 PdfData 快照；Go
  `FlushActive`/`FlushDocument` 将 `pdf_annotations` 写入
  `objects/<sha>/<sha>.json`（`annotations.json`）并更新信封
  `sidecars["annotations"]`（**Sidecar Object**）、递增 `rev`、刷新本地索引与 WebDAV 本地脏状态；
  原 PDF **Payload** 从不改写。打开时若存在 `sidecars["annotations"]` 则拉取并
  `viewer.importData(data)`。切 Tab（Go `OpenTab`/`ActivateTab`）、关 Tab
  （`CloseTab`）、失焦（`OnWindowBlur`）均同步 flush；`ackSaved` 按
  `edit_seq` 清理脏状态。
- **快捷键/锚点/视图状态**：`#page_N`/`page_N` 锚点调用 `viewer.setPage(n)`；
  打开时恢复 `page`/`zoom`/`rotation`；`getViewState()`/probe 报告页码、缩放、
  旋转与缩放模式到 Go tab 状态。
- **冲突与导出**：
  - `sidecars["annotations"]` 冲突：Go `MergePDFAnnotationsData` 按批注/评论 ID 与
    `updatedAt` 合并嵌套评论；时间戳相同的歧义条目返回逐条冲突列表，支持
    `annotation:<id>`/`comment:<id>` 的 `local|remote` 裁决；保留
    `keep_local`/`take_remote`/`save_as_copy` 三选一。关联批注对象在冲突详情
    构建时按需从远端拉取。
  - 原 PDF `payload.object_id` 冲突：元信息（文件名、大小、SHA-256、时间）对比 +
    `keep_local`/`take_remote`/`save_as_copy`。
  - 显式导出：PDF 插件工具栏按钮调用 `viewer.exportPdf(false)`，经
    `HostBridge.ExportAnnotatedPDF` 写入用户选择的输出路径；不改写 vault 原
    PDF **Payload** 或节点信封。仅此按需路径会懒加载 PDF tools worker/WASM。

## 自动化测试

```bash
# frontend
cd frontend
pnpm install --offline --frozen-lockfile
pnpm typecheck
pnpm test          # 47 passed
pnpm build         # vite build + copy-pdfjs-assets.mjs

# Go (worktree uses temporary go.work with absolute DocFabric path)
export GOWORK=/tmp/gowork-ticket10.work
CGO_ENABLED=0 go test ./...
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go build ./...
```

新增/更新测试覆盖：

- `frontend/tests/pdfPlugin.test.ts`：注册匹配/懒加载、离线资源 URL、首期配置与
  `persistence:"none"`、Range asset URL、sidecar `importData` 恢复、锚点/页码/
  缩放恢复、防抖 `exportData`、dirty probe/flush/ack、Lazy Asset Fetch 等待/取消、
  快捷键透传、逐条冲突裁决、显式导出。
- `internal/desktop/pdf_plugin_test.go`：`/pdfjs/` 离线静态资源 MIME/防穿越、
  `mygo://asset/<sha>` Range 206、导出副本不改写原 blob、SavePicker 路径、
  sidecar 在切 Tab/失焦/关 Tab 的同步 flush、WebDAV 推送、视图状态/锚点/
  `sidecars["annotations"]` 恢复、PDF 批注冲突面板合并与逐条裁决、运行时合并结果。
- `internal/app/pdf_plugin_test.go`：按 ID+updatedAt 合并批注与嵌套评论、
  同时间戳逐条裁决、逐条 keep_local/take_remote/save_as_copy 对 PDF 原文件冲突。
- `frontend/embed_test.go`：构建后的 `frontend.DistFS()` 包含 offline worker、
  中文 CMap 与标准字体。

## macOS WKWebView 实机烟测

环境：macOS 26/27 arm64（`XG-MAC.local`），真实隐藏 WKWebView，`typst` 可用；
使用既有 `-spike-verify` 基础设施并扩展 `cmd/guta/pdf_spike.go`：

```bash
export GOWORK=/tmp/gowork-ticket10.work
CGO_ENABLED=0 go build -o /tmp/guta-ticket10 ./cmd/guta
/tmp/guta-ticket10 -spike-verify
```

2026-12-22 实测输出（exit 0）：

```text
[PASS] Spike 1 & 2: ui.WebView loaded @docfabric/kdoc-editor-bundle and streamed mygo://asset/db959264248cf1fbadbdc162c79ec451366fddc59bacbbcf629083e6086771da
[PASS] Spike 1b: WebView Mod-k preserved in editor; host shortcuts [Mod-p Mod-s Mod-w Mod-t Mod-Shift-f] routed to Go
[PASS] Spike 5: PDF plugin rendered offline Chinese CMap ("中文测试"), Range/206 load, sidecar save/reload, annotated PDF export, shortcuts routed from Shadow DOM
[PASS] Spike 3: ncruces/go-sqlite3 WAL initialized cleanly under CGO_ENABLED=0
[PASS] Spike 4a: Hidden offscreen WebView rendered Mermaid to PNG (13653 bytes)
[PASS] Spike 4b: Typst + embedded mitex compiled formula PDF (15566 bytes)
ALL 5 DESKTOP TECHNICAL SPIKES PASSED
```

烟测具体证据：

- 生成一页使用 `/STSong-Light` + `/UniGB-UCS2-H` 的最小 PDF（文本 `中文测试`），
  WKWebView 中 `<pdf-viewer>` 状态 ready，canvas 有非零尺寸，`getDocumentModel()`
  返回文本包含 `中文测试`，证明 `Adobe-GB1-UCS2.bcmap` 等离线 CMap 生效。
- 页面内资源全局值确认 `workerSrc/cMapUrl/standardFontDataUrl` 均指向
  `mygo://localhost/pdfjs/...` 且无 `pdf_tools_bg.wasm` URL。
- 页面内 `fetch("mygo://asset/<sha>", {headers:{Range:"bytes=0-7"}})` 返回
  `206`、`Content-Range` 与 `%PDF-1.4` 前缀。
- 通过真实组件 `viewer.addAnnotation(...)` 添加含中文批注的批注，等待 Go 侧
  `sidecars["annotations"]` 落盘并校验 JSON 含 `spike-ann-1`/`中文批注` 且原 PDF
  字节未变；关闭并重开 Tab 后 `viewer.getAnnotations()` 中批注恢复。
- 点击显式导出按钮后，`HostBridge.ExportAnnotatedPDF` 写出有效带批注 PDF
  （含 `PdfViewerData` 标记），原 PDF blob 仍保持不可变。
- 从 `<pdf-viewer>` Shadow DOM 内元素派发 `Mod-p`/`Mod-s`/`Mod-Shift-f`/`Mod-w`，
  Go `ShortcutHistory` 收到全部快捷键。

环境限制/说明：烟测的保存对话框由测试替换为固定临时路径（不弹真实系统对话框）；
`-spike-verify` 是隐藏窗口自动化验证，不等同于人工交互式 UI 走查；纯扫描图片型
PDF 的 OCR 不在本 ticket 范围。

## 离屏中文逐页抽取与批注评论索引（Ticket 11）

- **离屏 PDF 抽取服务**：`internal/desktop/pdf_extractor.go` 的
  `OffscreenPDFTextExtractor` 通过共享的 `offscreenWebView` 隐藏窗口生命周期
  （`internal/desktop/offscreen.go`，与 `OffscreenMermaidRenderer` 对称）加载
  `/?mode=pdf-extract`，在页面内调用 `setPdfJsResources()`（同一套
  `mygo://localhost/pdfjs/...` 离线 Worker / CMap / 标准字体）、
  `createHeadlessViewer()` 与 `getDocumentModel()` 按页返回文本
  （`frontend/src/pdfExtraction.ts`），并在结束时始终调用
  `unloadDocument()` / `destroy()`；Go 侧超时/取消或关闭时销毁隐藏窗口释放内存。
- **后台队列与降级**：PDF 页面抽取通过 `ContentExtractor` 接入后台索引队列
  （去重、2 并发限制、取消、可配置超时 `WithExtractionTimeout`）。仅远端可用
  （Lazy Object Fetch 尚未落盘）的 PDF 不会触发下载/抽取，待
  `NotifyObjectAvailable`（WebDAV 下载或 `FetchNodeObject` 完成）后重新入队。
  无文本层扫描件写入 `no_text_layer` / `page_count` 元数据，不生成 `page_<n>`
  分片，仅保留标题/标签检索，并通过 UI 通知条与 MCP `doc_read.notice` 明确提示
  首期不支持 OCR。
- **批注评论索引**：Go 侧解析 `sidecars["annotations"]` 的 `PdfData` JSON，将批注
  内容与评论线程文本写入 `pdf_comment_<id>` 分片并记录所属页码；批注更新时
  仅增量刷新评论分片，保留既有 `page_<n>` 正文分片而不重跑页面抽取。搜索命中
  批注评论时 `anchor` 指向 `page_<n>`，`OpenSearchResult` / `OpenDocumentAt`
  通过既有插件锚点路由调用 `viewer.setPage(n)`；MCP `doc_read` 支持
  `page_range` / `block_ids` 同时返回正文页与批注评论。
- **验证**：`cmd/guta/pdf_spike.go` 新增 Spike 6，使用真实隐藏 WKWebView 抽取
  多页中文 PDF（`中文第一页 cjkpage1` / `中文第二页 cjkpage2`）、索引批注评论并
  验证扫描件降级；`-spike-verify` 输出 `ALL 6 DESKTOP TECHNICAL SPIKES PASSED`。
