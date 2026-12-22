# PDF Viewer 离线 Vendor 备忘

Gota 通过离线 `.tgz` 消费自研 `/Users/xiaogang/github/jacktea/pdf-viewer` 的
`@jacktea/pdf-viewer-core` 与 `@jacktea/pdf-viewer-component`（见 [ADR-0005](./adr/0005-vendor-tarballs-for-inhouse-frontend-components.md)）。

## 同步与校验

```bash
node scripts/sync-pdf-viewer-tarball.mjs            # 构建上游、同步 tarball、更新 lockfile 并验证离线安装 + vite build
node scripts/sync-pdf-viewer-tarball.mjs --check    # 校验 vendor 产物、前端引用、lockfile 与已安装内容
```

- 上游打包脚本：`/Users/xiaogang/github/jacktea/pdf-viewer/scripts/pack-offline-tarballs.mjs`
  - 将 `@jacktea/pdf-viewer-component` 对 `@jacktea/pdf-viewer-core` 的 `workspace:*`
    改写为精确版本，并固定运行期依赖版本。
  - 仅打包 `package.json`、`README.md` 与 `dist/`，不含 raw `src/`。
  - `@jacktea/pdf-viewer-component` 的 `dist/` 包含 `pdf.worker.min.mjs`、
    `cmaps/`（含中文 `Adobe-GB1-UCS2.bcmap`）与 `standard_fonts/`。
- Gota 侧在 `frontend/pnpm-workspace.yaml` 中将 `@jacktea/pdf-viewer-core` override 到
  `frontend/vendor/` 的本地 tarball，避免 pnpm 从 registry 解析组件传递依赖。

## 上游最小适配（ticket 09）

- 配置新增 `persistence?: "localStorage" | "none"`（默认 `"localStorage"`）。设为
  `"none"` 时，`annotation-coordinator.ts` 与 `comment-thread-service.ts` 完全跳过
  `localStorage` 读写，由宿主通过 `exportData()` / `importData()` 管理 Sidecar Asset。
- 配置新增 `ignoredShortcuts?: readonly string[]` 与
  `onHostShortcut?: (shortcut: string, event: KeyboardEvent) => void`。组件在宿主元素
  捕获阶段监听 `keydown`，即使焦点位于 `<pdf-viewer>` Shadow DOM 内（或内部处理
  调用了 `stopPropagation()`）也会稳定回调，且不修改原生事件。

## 备忘：`pdf_tools_bg.wasm` 路径差异（首期不触发）

上游 `packages/core/src/pdf-tools/wasm-url.ts` 引用的是
`new URL("./pkg/pdf_tools_bg.wasm", import.meta.url)`，而
`packages/core/package.json` 的构建脚本将 WASM 拷贝到 `dist/pdf_tools_bg.wasm`
（`packages/core/tsup.config.ts` 打包时会重写该路径）。首期关闭
`pageEditing` / `watermarks` 且不加载 `pdf_tools_bg.wasm`，因此不触发该差异；
未来开启相关功能时需统一源路径与 `dist/` 产物路径并补充打包校验。
