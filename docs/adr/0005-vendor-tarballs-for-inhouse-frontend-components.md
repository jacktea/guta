# 三大自研前端组件统一采用离线 Vendor Tarball 消费

我们决定对 Gota 依赖的三大自研前端核心组件——`@docfabric/kdoc-editor-bundle`（KDoc 编辑器与 Diff）、`@drawing-board/designer`（**Drawing** 设计器）以及 `@jacktea/pdf-viewer-component` + `@jacktea/pdf-viewer-core`（PDF 阅读与批注器）——统一采用离线 `.tgz` 打包同步进 `frontend/vendor/` 的方式消费，不强制走公共 npm Registry 发版。

## Considered Options

- **直接消费公共 npm Registry 已发布版本**：无需在仓库内维护 `.tgz` 产物，但 `drawing-board` 目前使用内部私有 Nexus 注册表，`pdf-viewer` 与 `DocFabric` 在联调适配 Gota 时需频繁修改宿主接口，强制发版会显著放大迭代摩擦。
- **合并为单一超级 Monorepo**：代码共享最直接，但破坏三个独立仓库的演进节奏、语言工具链与发布边界。

## Consequences

- 构建完全确定且支持离线复现；与 DocFabric 现有的 `pack:editor-sdk` 及 `scripts/sync-drawing-board-tarball.mjs` 实践保持工程一致。
- 必须在 `pdf-viewer` 与 `drawing-board` 的打包脚本中显式处理 `workspace:*` 依赖替换、编译产物检查（禁止泄露 raw `src/`）与 Worker / 静态资源完整性校验。
- 后续同步上游改动时，以显式更新 `frontend/vendor/*.tgz` 并通过前端构建与测试为准，不会在 CI 或本地安装阶段发生隐式版本漂移。
