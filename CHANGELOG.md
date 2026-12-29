# 更新日志

## 0.0.1

首个正式版本。

### 主要功能

- **跨平台桌面客户端**：基于 MyGo 构建的原生桌面外壳，支持 macOS、Windows 与 Linux，提供中文界面与系统凭据存储。
- **本地优先知识库**：单 Vault 管理，Node Envelope v3 格式无关存储、内容寻址对象与级联回收站。
- **多格式编辑与预览**：富文本（KDoc）、Markdown、画板、PDF 与通用文件插件；支持图片粘贴/拖放、双向链接与 PDF 批注。
- **检索与导航**：SQLite FTS5 中英文全文搜索、命令面板、文档大纲与反向链接。
- **导入导出**：导入 `.md` / `.docx` / `.dfpkg`；导出 `docx` / `pdf` / `md` / `epub` / `zip` / `dfpkg`，支持 Mermaid 图表与公式渲染。
- **静态站点发布**：一键导出只读 SPA 静态站点，支持子路径部署、离线搜索、增量安全覆写与 `guta publish` CLI。
- **WebDAV 同步**：增量同步、Lazy Object Fetch、冲突合并与安全 GC。
- **AI 与 MCP**：BYOK AI 侧边栏（OpenAI-Compatible / Ollama / Anthropic）与 Proposal 差异审阅；内置 MCP Streamable HTTP 与 stdio 服务。
- **依赖更新**：`github.com/jacktea/kdoc` 与前端 `@jacktea/kdoc-*` SDK 升级至 `0.0.3`。
