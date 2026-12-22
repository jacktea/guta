# 泛化节点信封 v2 与内容寻址载荷存储

为支持 PDF、DOCX、PPTX、原生 Markdown 与 **Drawing** 等多类型知识文档，我们决定沿用并泛化现有的「**Node Envelope** + **Asset**」模型：将 `vault.json` 升级至 `schema_version: 2`，同时**保留 `docs/<id>.kdoc.json` 文件名后缀不变**，在信封内通过 `doc_type` 区分文档类型。既有 `kdoc` 文档继续内联存储正文，所有新增 **Document Type** 的载荷本体（含 Markdown 原文、画板 ViewSchema JSON 及其 SVG/PNG 快照、PDF 与 Office 二进制）以及 **Embedded Drawing** 修订映射（`embedded_drawings`）一律落盘至不可变的 `assets/` 目录，从而保持 WebDAV 远端根目录仅 `{vault.json, docs/, assets/}` 三元拓扑不变。

## Considered Options

- **Obsidian 式透明本地文件目录**：外部工具可直接读写原文件，但会推翻现有 **Page-as-Folder**、重命名/移动零 WebDAV `MOVE`、稳定节点 ID 双链与既有同步协议。
- **外部路径快捷方式（混合外链）**：大文件不入 **Vault**、不同步，无法支撑跨设备知识库体验。
- **新增顶级 `drawings/` 同步目录**：扩展 WebDAV `PROPFIND`、绑定校验与三向同步状态机，复杂度显著增加且破坏与旧版客户端的远端目录兼容性。
- **将信封文件名改为 `docs/<id>.node.json` 并双读兼容**：磁盘语义略纯净，但迫使 WebDAV、文件监听、冲突暂存与 GC 长期维护双后缀映射或执行破坏性远端迁移。

## Consequences

- 存量 **Vault** 与远端 WebDAV 无需重命名迁移即可平滑升级；目录树扫描、加密与增量发现仍保持轻量化。
- 磁盘上的非 KDoc **Node Envelope** 仍以 `.kdoc.json` 结尾，属于内部存储格式约定，未来阅读代码时不应误判为“仅存放 KDoc”。
- WebDAV 同步与附件 GC 必须统一通过 `Node.ReferencedAssetIDs()` 收集所有引用（正文资产、**Sidecar Asset** 与 **Embedded Drawing**），否则新类型载荷会被漏同步或误删除。
