# Drawing Board 离线 Vendor 与 WKWebView Worker 尖刺结论

Gota 通过离线 `.tgz` 消费自研 `/Users/xiaogang/github/jacktea/drawing-board` 的
`@drawing-board/designer`（见 [ADR-0005](./adr/0005-vendor-tarballs-for-inhouse-frontend-components.md)
与 [架构文档 §7.1 / §8.1](./multi-format-plugin-architecture.md)）。

## 同步与校验

```bash
node scripts/sync-drawing-board-tarball.mjs            # 构建上游、打包、更新 frontend/vendor + package.json + lockfile，并验证离线安装与 vite build
node scripts/sync-drawing-board-tarball.mjs --check    # 校验 vendor 产物、lockfile integrity、Vite 配置、已安装包导出与 5 个 Worker 资源
```

- 上游默认路径：`/Users/xiaogang/github/jacktea/drawing-board`（可用位置参数或
  `DRAWING_BOARD_REPO` 覆盖）。
- 同步只执行 `pnpm --filter @drawing-board/designer build` 与 `pnpm pack`；构建产物落在
  上游被 `.gitignore` 忽略的 `packages/designer/dist/`，不会修改或提交上游受版本控制的源码。
- 当前 vendor 产物：
  - `frontend/vendor/drawing-board-designer-0.2.0.tgz`
  - 大小 `1,287,443` bytes，`220` 个文件，SHA-256
    `557a919ef80dc631c678f5efdd06614ea42b8fbf6d6ef5272588ba630cb68bef`
  - 仅包含 `package.json`、`README.md` 与 `dist/`；无 raw `src/`，无非 `.d.ts` 的 `.ts`
  - 包含 `dist/designer.js`、`dist/svg.js`、`dist/v2-layout.js`、类型声明与全部 5 个布局
    DedicatedWorker 产物：
    `flow-product-worker-*`、`legacy-product-worker-*`、`sequence-product-worker-*`、
    `tiered-product-worker-*`、`worker-entry-*`
- 脚本在 `--check` 中校验：
  1. `frontend/vendor/` 仅有一个 `drawing-board-designer-*.tgz`，文件名与包版本一致；
  2. tarball 文件白名单、无 raw `src/`/`.ts`、必需入口与 5 个 Worker 齐全、`package.json`
     无 `workspace:` 协议；
  3. `frontend/package.json` 引用 `file:./vendor/<tarball>`；
  4. `frontend/pnpm-lock.yaml` 包含该本地 tarball 条目，且记录的 `integrity`
     与实际 `.tgz` 的 SHA-512 一致；
  5. `frontend/vite.config.ts` 在 `optimizeDeps.exclude` 中排除
     `@drawing-board/designer`；
  6. `frontend/node_modules/@drawing-board/designer` 已安装且无 `src/`，Node 导入
     `@drawing-board/designer/svg`（`viewSchemaToSvg`）与根入口（`prepareViewSchema` /
     `createEmptyViewSchema`）可用，`v2-layout` 解析到 `dist/v2-layout.js`，5 个 Worker
     文件存在；
  7. 若存在 `frontend/dist`，校验 Vite 构建产物中已输出 5 个 Worker 资源。

### 前端配置要点

- `frontend/package.json` 新增
  `"@drawing-board/designer": "file:./vendor/drawing-board-designer-0.2.0.tgz"`；
  `pnpm-lock.yaml` 同时锁定其运行期依赖 `@antv/x6@3.1.8` 与 `tslib@2.9.1`。
  `pnpm install --offline --frozen-lockfile` 在本地 pnpm store 已缓存这些依赖时可离线完成。
- `frontend/vite.config.ts` 配置 `optimizeDeps.exclude: ["@drawing-board/designer"]`，
  避免预打包破坏包内基于 `import.meta.url` 的 Worker 相对 URL。
- 静态资源处理：上游预构建产物中的 Worker URL 形如
  `new URL(/* @vite-ignore */ "" + new URL("assets/flow-product-worker-*.js", import.meta.url).href, import.meta.url)`。
  Vite 构建会重写内部 `new URL(...)`，把 5 个 Worker 以带 hash 的文件名输出到
  `frontend/dist/assets/`，且相对路径仍正确解析到同目录；**无需额外 Vite 插件或 wasm 配置**
  （`@drawing-board/designer` 不包含 wasm 资产）。
- 额外构建入口 `frontend/drawing-board-spike.html`（源文件
  `frontend/src/spike/drawingBoardSpike.ts`）用于在真实 `mygo://localhost/` 下回归验证
  Designer 与 Worker；`-spike-drawing-board` 使用该页面。

## macOS WKWebView 实机尖刺

### 执行命令与环境

```bash
cd frontend && pnpm build
go run ./cmd/gota -spike-drawing-board
```

- 实机环境：macOS `27.0.1` (Build `26A434`)，`CGO_ENABLED=0`，MyGo `v1.0.0-beta.14`
  的真实 WKWebView（隐藏窗口 `WindowOptions{Hidden: true}`，沿用现有离屏 Mermaid 渲染器模式）。
- WebView UA：`Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko)`。
- 页面：`mygo://localhost/drawing-board-spike.html`（origin `mygo://localhost`）。

### 实测结果（一次完整通过运行）

| 检查项 | 结果 |
| :--- | :--- |
| 动态导入 `@drawing-board/designer` | `24 ms` |
| `prepareViewSchema()` | `ok=true`，`3 ms` |
| `<drawing-board-designer>` 挂载 | `connected=true`、shadowRoot 存在、`[part="canvas"]` 存在、`1200x780`，挂载 `222 ms` |
| 首帧耗时（见下方限制说明） | `249 ms`（从页面 spike 开始到 DOM 挂载 + 两个 macrotask） |
| `element.toSvg({ preserveDimensions: true })` | `2 ms`，`3020` bytes，含图形文本 `Spike Source` / `Spike Target` |
| `svgToPngBlob(svg, { scale: 1 })` | `46 ms`，`9893` bytes，`image/png`，PNG magic 校验通过 |
| 5 个布局 Worker | 全部构造、收到消息、HTTP `200`、`text/javascript; charset=utf-8`、同源 `mygo://localhost` |
| Worker 错误 / `messageerror` | 0 |
| `window` 错误 / unhandledrejection | 0 |
| CSP violation | 0（页面未设置限制性 CSP；无需调整 CSP） |
| `console.error` / `console.warn` | 0 |
| 总耗时 | `5034 ms`（含 5 次完整布局求解） |

Worker 逐个证据：

| Worker | 加载 URL | MIME | 首条消息时间 | 对应布局结果 |
| :--- | :--- | :--- | ---: | :--- |
| `flow-product-worker` | `mygo://localhost/assets/flow-product-worker-Cj4KhTQP-C6N_5mOw.js` | `text/javascript; charset=utf-8` | `341 ms` | `preview` / `flowchart`，`42 ms` |
| `legacy-product-worker` | `mygo://localhost/assets/legacy-product-worker-D6oSmqEI-BF945zwv.js` | `text/javascript; charset=utf-8` | `1032 ms` | `preview` / `legacy-v1`，`687 ms` |
| `tiered-product-worker` | `mygo://localhost/assets/tiered-product-worker-lIHXN3CE-BZoxlhEq.js` | `text/javascript; charset=utf-8` | `2037 ms` | `preview` / `tiered-architecture`，`1001 ms` |
| `worker-entry`（ELK） | `mygo://localhost/assets/worker-entry-BcuK_yqV-D59bXzg9.js` | `text/javascript; charset=utf-8` | `3090 ms` | `preview` / `elkjs`，`1092 ms` |
| `sequence-product-worker` | `mygo://localhost/assets/sequence-product-worker-BvZQBQzf-tCSsX7O8.js` | `text/javascript; charset=utf-8` | `4032 ms` | `preview` / `sequence`，`862 ms` |

尖刺同时通过 Go 侧结构化校验
（`internal/desktop/drawing_board_spike.go` 的 `ValidateDrawingBoardSpikeReport`，
对应单元测试 `internal/desktop/drawing_board_spike_test.go`）后才打印
`DRAWING BOARD WKWEBVIEW SPIKE PASSED`。

## 结论与注意事项

1. **Worker 兼容性通过**：5 个 DedicatedWorker 均能从 `mygo://localhost/assets/*.js`
   以 ES module Worker 方式加载，`mygo://` 协议返回 `text/javascript; charset=utf-8`，
   同源校验通过，无 MIME / 同源 / CSP 报错。`mygo://localhost/` 静态文件 MIME 行为另有
   `TestProtocolHandlerServesFrontendWorkerWithJavaScriptMIME` 回归保护。
2. **Vite/CSP 无需额外调整**：只需 `optimizeDeps.exclude: ["@drawing-board/designer"]`；
   Vite 自动输出并重写 5 个 Worker 资源，未引入 CSP header，也没有 CSP 违规。
3. **隐藏 WKWebView 限制**：
   - 隐藏窗口的 `window.innerWidth/innerHeight` 为 `0x0`，且 `requestAnimationFrame`
     被挂起（实测 `rafFired=false`）。尖刺为 Designer 根元素指定固定 `1200x780` 像素尺寸，
     首帧耗时以“组件 `updateComplete` + 两个 macrotask + 布局尺寸可读”作为代理指标，
     并非真实合成器上屏时间；如需真实 paint 首帧，需在可见窗口单独测量。
   - 后续 ticket 07 在真实界面中挂载时使用正常可见容器即可，不受该隐藏窗口限制。
4. **组件集成提示（ticket 07）**：
   - 同时设置 `modelElements`（即使为空数组）与 `viewSchema` 才会渲染画布 shell，缺一显示空状态；
   - `sequence` 布局 `previewAutoLayoutAsync` 需要显式传 `reselectPorts: true` 与
     `reroute: "all"`，否则保护性拒绝并返回 `UNSUPPORTED_CONSTRAINT`；
   - 运行时依赖 `@antv/x6` 与 `tslib` 由 lockfile 固定；完全冷启动的离线环境需要这些
     第三方包已在 pnpm store 中（或未来将其也纳入离线 vendor）。
5. **上游仓库状态**：同步过程仅重建上游被忽略的 `packages/designer/dist/` 并打包，
   未修改或提交 `/Users/xiaogang/github/jacktea/drawing-board` 中任何受版本控制的脏文件。
