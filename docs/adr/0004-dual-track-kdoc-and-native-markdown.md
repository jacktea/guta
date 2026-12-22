# KDoc 与原生 Markdown 双轨并存

我们决定将结构化 KDoc 与原生 Markdown 作为两个并存的一等 **Document Type** 和独立 **Document Plugin**：KDoc 继续作为默认富文本/块级编辑体验（复用 `@docfabric/kdoc-editor-bundle`、`kdoc-diff`、块级 Patch 与 `.dfpkg` 无损往返）；原生 `.md` 文件则原样以文本 **Asset** 存放，由基于 CodeMirror 6 的源码优先编辑器（支持纯源码、左右分屏实时预览与纯阅读态切换）打开，保证字节级源码保真。用户在拖入或添加文件时默认保留原格式收纳为对应一等 **Node**，同时保留独立的「导入并转为 KDoc」显式入口。

## Considered Options

- **将所有 `.md` 强制转换为 KDoc 存储**：只有一套编辑器，但解析再序列化会改写用户的缩进、Frontmatter、空行和特殊方言，无法保证原文件无损往返。
- **以 Markdown 替代 KDoc 成为唯一主力格式**：生态更通用，但会丢弃已投入建设的块级 Patch、**Embedded Drawing**、`kdoc-diff` 可视化合并与 DocFabric `.dfpkg` 兼容性。
- **使用所见即所得（WYSIWYG）纯 Markdown 编辑器**：与 KDoc 富文本体验高度重叠，且依然存在重排用户原始 Markdown 语法的风险。

## Consequences

- 两种笔记体验清晰互补：KDoc 负责块级排版与结构化文档创作，原生 Markdown 负责精确控制源码的文本写作与外部 `.md` 资料无损收纳。
- MCP 与 AI 侧栏必须按 **Document Type** 区分写入通道：`doc_patch_blocks` 仅限 `kdoc`，`markdown` 则走独立的文本级修订入口（同样默认生成 **Proposal**）。
- **Conflict** 合并界面按类型分派：KDoc 走 `kdoc-diff`，原生 Markdown 走文本 Diff 合并。
