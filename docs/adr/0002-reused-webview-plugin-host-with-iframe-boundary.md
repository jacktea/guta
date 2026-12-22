# 单复用 WebView 插件宿主与受限 iframe 扩展边界

引入多格式文档后，我们决定继续维持主内容区**仅维护 1 个复用 `ui.WebView`**，并将前端宿主升级为统一的 `DocumentPluginHost`：首期所有内置官方 **Document Plugin**（KDoc、原生 Markdown、**Drawing**、PDF）在主 WebView 内按需 code-split 懒加载并直挂，共享主题与宿主快捷键路由；同时在协议层与前端预留 `mygo://plugin/<plugin_id>/...`、`mygo://font/...` 以及受限 `iframe ?host=parent`（`sandbox` + `postMessage`）适配层。这样既能保证轻量内存与丝滑交互，又可在不将数十 MB 的 WASM 编入主二进制的前提下，为未来第三方前端插件与 `storytold` WASM Office 插件（WordCraft / DeckCraft / GridCraft）留出零内核改造的接入位。

## Considered Options

- **每个打开的 Tab 创建独立原生 `ui.WebView`**：切换 Tab 免重载，但多标签内存成倍增长，且需重写现有单 WebView 焦点与脏缓冲探测体系。
- **首期所有插件（含内置官方插件）全部跑在 `iframe` 沙箱中**：隔离彻底，但会显著抬高快捷键透传、剪贴板、`[[` 双链浮层定位与焦点管理的工程复杂度。
- **放弃 `CGO_ENABLED=0`，绑定 macOS `QLPreviewView` 或把 LibreOffice/WASM 打进主安装包**：破坏跨平台纯 Go 单二进制定位并使安装包急剧膨胀。

## Consequences

- 官方内置插件与第三方/重型插件明确分层：前者直挂享受零序列化开销，后者运行在受限 `iframe` 并通过 `postMessage`（`ready / open / save / dirty / error`）与宿主通信。
- 预留 `mygo://font/...` 白名单通道用于未来向 WASM 插件供给本机/自带中文字体，规避 WASM 沙箱内的中文“豆腐块”缺字问题。
- Office（DOCX / PPTX）内置预览首期搁置，不捆绑任何 `storytold` WASM 包；相关接入推迟至 Phase 4 按需评估。
