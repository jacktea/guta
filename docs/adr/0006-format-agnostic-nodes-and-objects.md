# 格式无关节点结构与统一内容寻址对象存储

为使文档树脱离 KDoc 演进耦合、让未来新增任意文档类型无需改动存储拓扑、同步引擎与垃圾回收，我们决定将存储模型升级为 `vault.json` `schema_version: 3`（直接破坏性切换，不兼容旧 v1/v2 **Vault**）：同步区根目录改为 `{vault.json, nodes/, objects/}`，所有节点（含 **Folder** 与全部文档）统一以纯结构文件 `nodes/<id>.json` 存储，所有文档载荷本体——包括规范化后的 KDoc JSON、Markdown 原文、画板 schema、PDF、Office 二进制以及 **Sidecar Object**——一律落盘至 `objects/<sha[:2]>/<sha>.<ext>`。`vault.json` 移除 `kdoc_schema_version`，各格式版本下沉至 `payload.schema_version` 与载荷本体内部；**Node Envelope** 去掉所有硬编码的类型专属扁平字段，收敛为 `doc_type`（开放字符串）、`content_hash`、`payload`、`sidecars`（`map[string]ObjectRef`）与不透明 `meta`（`map[string]any`）。同时将 `internal/vault` 核心层与 `DocFabric/pkg/kdoc` 彻底解耦，把 `kdoc` 校验、文本提取与内嵌引用扫描封装为独立适配器。

## Considered Options

- **继续沿用 ADR-0001 的节点信封 v2（`docs/<id>.kdoc.json` + 内联 KDoc + 扁平专属字段）**：曾经为了避免远端迁移而采用，但已放弃——磁盘后缀与内联正文让文档树持续绑定 KDoc，每新增一种文档类型都要修改 `Node` 结构体、冲突合并、同步引用收集与校验逻辑。
- **集中式单文件文档树清单（如 `tree.json`）**：单文件可读性更强，但两台设备并发新建、移动或重命名不同节点时会触发整棵树的同步冲突，且文档规模增长后每次小改动都要重写整份清单；因此继续采用每节点独立结构文件 + `.vault/index.db` 派生树视图。
- **无扩展名的纯 `objects/<sha[:2]>/<sha>` 布局**：字节级去重更彻底，但人工排查与目录浏览无法辨认文件类型；因此保留扩展名 `objects/<sha[:2]>/<sha>.<ext>`。
- **引入运行时声明式 Schema DSL 定义新文档类型**：虽然能减少新增类型的代码改动，但需要维护一套跨 Go/TS 的 Schema 解释器，复杂度失控；改用开放信封 + 未知类型无损透传 + 代码侧按类型注册适配器。
- **将正文内双链/资源协议从 `kdoc://` 改为 `gota://`**：命名更中立，但会迫使修改上游 `DocFabric` 或维护双向 URI 转换层；本轮保留 `kdoc://doc/` 与 `kdoc://asset/` 作为 DocFabric 生态互通协议，桌面 WebView 协议 `mygo://` 同样保持不变。
- **仅重构存储层并保留 `desktop`/`mcp`/`frontend` 旧扁平字段适配**：短期改动略小，但会留下双轨字段映射；由于当前处于开发期无历史包袱，全栈一次性对齐 `object`/`payload`/`sidecars`/`meta`。

## Consequences

- **替代关系**：本决策取代已删除的旧 ADR-0001（节点信封 v2 与内容寻址 Blob）。[ADR-0003](./0003-sidecar-pdf-annotations-and-offscreen-extraction.md) 与 [ADR-0004](./0004-dual-track-kdoc-and-native-markdown.md) 方向保持不变，其中 `0003` 的批注数据存储在 `sidecars["annotations"]` **Sidecar Object** 中。
- **新设备零状态还原**：全新安装的客户端打开同步过来的 `{vault.json, nodes/, objects/}` 目录（若启用加密则提供同一密钥）即可完整重建文档树、内容、批注、预览与 `.vault/index.db`，本机 `.vault/` 目录不参与同步。
- **统一 `content_hash` 与同步触发**：所有文档类型的 `content_hash` 统一为 `"sha256:" + payload.object_id`（`kdoc` 写入前做 canonical JSON 序列化）；`sidecars` 变更不改变 `content_hash`（例如新增 PDF 批注不会误判为原 PDF 内容冲突），但仍会因信封整文件 `file_sha256` 变化而正常同步。
- **内嵌画板与副产物约定**：1 对多的内嵌画板以 `"embedded_drawing/<id>#<ver>/schema|svg|png"` 键存入 `sidecars`，`title`/`width_px`/`height_px` 存于对应 `/schema` 条目的 `meta`（若仅存在预览则存于首个条目）；未来新增类型的专属字段一律放入 `sidecars` 或 `meta`。
- **GC 保守安全边界**：`Node.ReferencedObjectIDs()` 统一汇总 `payload.object_id`、`sidecars[*].object_id` 与类型适配器扫描的正文内嵌引用。若某类型适配器声明正文可能内嵌对象引用（如 `kdoc`、`markdown`）且其 `payload` 本地不可读，GC 必须标记 `Unsafe = true` 并拒绝删除任何对象；同时 `kdoc` 与 `markdown` 正文默认全量拉取，不走 **Lazy Object Fetch**。
- **`doc_type` 粒度、标识符约束与未知类型兜底**：`doc_type` 保持顶层内容语义族（内置 `kdoc`、`markdown`、`drawing`、`file`），标识符须匹配 `^[a-z0-9][a-z0-9._-]{0,63}$`（小写字母或数字开头，总长 1–64 字符，仅允许小写字母、数字、`.`、`_`、`-`）；PDF/DOCX/PPTX 归在 `file` 下由插件和提取器按 `(doc_type, mime_type)` 分发；存储层不拒绝合法的未知 `doc_type`，未知类型无损存储、同步、透传 `sidecars`/`meta`，打开时回退到占位插件。
- **依赖边界约束**：`internal/vault` 核心包（`Node`、树操作、GC、同步接口、SQLite 索引核心）必须保持零 import `DocFabric/pkg/kdoc`，并在验收时通过依赖检查锁定。
