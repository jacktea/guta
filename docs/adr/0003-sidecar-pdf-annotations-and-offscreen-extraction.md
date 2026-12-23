# PDF 独立 Sidecar 批注存储与离屏中文文本抽取

我们决定直接集成自研 `@jacktea/pdf-viewer-component` 作为 PDF 的 **Document Plugin**，禁用其内置 `localStorage` 自动读写，并将批注与评论通过 `exportData()` 持久化为独立的 `PdfData` JSON **Sidecar Object**（更新 **Node Envelope** 上的 `sidecars["annotations"]`，不改写原 PDF 二进制）；首期关闭 `pageEditing`（删页/重排）与 `watermarks`（水印），聚焦阅读、批注、评论、大纲与缩略图。PDF 中文全文抽取复用 Gota 现有的隐藏离屏 WebView 调用 `createHeadlessViewer().getDocumentModel()`，同时将批注评论文本一并写入分片检索表，首期不做扫描件 OCR。

## Considered Options

- **每次批注都调用 `exportPdf()` 将批注嵌入写回 PDF 二进制**：生成自包含文件，但大体积 PDF 每次加一条高亮或评论都要整文件重算哈希并全量触发 WebDAV 重传。
- **使用纯 Go PDF 解析库抽取全文**：避免依赖离屏 WebView，但纯 Go 生态对中文 CJK 字体与 ToUnicode CMap 的兼容性普遍较差，检索容易乱码漏字。
- **首期同时集成扫描件 OCR（如 Vision / Tesseract）**：扩大纯图片 PDF 覆盖面，但引入平台 CGO 绑定、权限或重型运行时依赖，拖慢首期交付。

## Consequences

- 大体积 PDF（数十至数百 MB）的批注保存与多端同步仅传输数 KB JSON，原 PDF 内容哈希保持不变，且批注评论可直接被全文检索命中并跳页。
- 需要带批注外发时，由用户显式触发导出 PDF（届时再调用 `exportPdf()`）；若未来打开 `pageEditing` 或 `watermarks`，需同步对齐 `pdf-viewer` 上游 `wasm-url.ts` 与打包路径差异。
- 上游 `pdf-viewer` 必须补齐禁用 `localStorage` 自动持久化与宿主快捷键透传（`ignoredShortcuts`）两项最小改动后才能接入多端同步场景。
