import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { Window } from "happy-dom";
import {
  PDFJS_STATIC_BASE,
  buildPdfViewerConfig,
  createPdfPlugin,
  isPdfDescriptor,
  pdfJsResources,
  resolvePdfLocale,
  resolvePdfTheme,
  type PdfViewerLike,
  type PdfViewerModuleLike,
} from "../src/plugins/pdfPlugin.ts";
import {
  buildPdfDataFromViewer,
  mergePdfAnnotationsData,
  parsePageAnchor,
} from "../src/plugins/pdfAnnotations.ts";
import {
  listBuiltinPlugins,
  loadDocumentPluginById,
  matchDocumentPlugin,
} from "../src/plugins/registry.ts";
import type { PluginHostContext } from "../src/plugins/types.ts";

let win: Window;

before(() => {
  win = new Window({ url: "mygo://localhost/" });
  for (const key of [
    "window",
    "document",
    "navigator",
    "HTMLElement",
    "Element",
    "Node",
    "Text",
    "DocumentFragment",
    "Event",
    "CustomEvent",
    "KeyboardEvent",
    "MouseEvent",
    "MutationObserver",
    "ResizeObserver",
    "getComputedStyle",
    "DOMParser",
    "Range",
    "Selection",
    "requestAnimationFrame",
    "cancelAnimationFrame",
    "File",
    "Blob",
    "FileReader",
  ] as const) {
    const val = key === "window" ? win : (win as unknown as Record<string, unknown>)[key];
    if (val !== undefined) {
      Object.defineProperty(globalThis, key, {
        configurable: true,
        writable: true,
        value:
          typeof val === "function" && !/^[A-Z]/.test(key) ? val.bind(win) : val,
      });
    }
  }
});

after(() => {
  win.document.body.innerHTML = "";
});

async function wait(ms: number) {
  await new Promise((resolve) => setTimeout(resolve, ms));
}

interface FakeViewerState {
  page: number;
  scale: number;
  rotation: number;
  scaleMode: string;
  pageCount: number;
  status: string;
}

interface FakeViewer {
  el: PdfViewerLike;
  state: FakeViewerState;
  loadedUrls: string[];
  importedData: Record<string, unknown>[];
  configs: Record<string, unknown>[];
  exportDataCalls: number;
  exportPdfCalls: number;
  setPageCalls: number[];
  annotations: Record<string, unknown>[];
  threads: Record<string, unknown>[];
  exportPdfImpl: () => Promise<Uint8Array>;
  emit(type: string, detail?: unknown): void;
}

function createFakeViewer(): FakeViewer {
  const el = win.document.createElement("div") as unknown as PdfViewerLike & HTMLElement;
  const state: FakeViewerState = {
    page: 1,
    scale: 1,
    rotation: 0,
    scaleMode: "width",
    pageCount: 5,
    status: "ready",
  };
  const fake: FakeViewer = {
    el,
    state,
    loadedUrls: [],
    importedData: [],
    configs: [],
    exportDataCalls: 0,
    exportPdfCalls: 0,
    setPageCalls: [],
    annotations: [],
    threads: [],
    exportPdfImpl: async () =>
      new Uint8Array([0x25, 0x50, 0x44, 0x46, 0x2d, 0x31, 0x2e, 0x37, 0x0a]),
    emit(type: string, detail?: unknown) {
      el.dispatchEvent(new win.CustomEvent(type, { detail } as never) as never);
    },
  };
  Object.assign(el, {
    setConfig(config: Record<string, unknown>) {
      fake.configs.push(config);
    },
    async loadDocument(src: string) {
      fake.loadedUrls.push(src);
      state.status = "ready";
    },
    async importData(data: Record<string, unknown>) {
      fake.importedData.push(data);
    },
    async exportData() {
      fake.exportDataCalls += 1;
      return {
        version: "1.0",
        annotations: fake.annotations.map((a) => ({ ...a })),
        templates: [],
      };
    },
    async exportPdf() {
      fake.exportPdfCalls += 1;
      return fake.exportPdfImpl();
    },
    getAnnotations() {
      return fake.annotations;
    },
    getCommentThreads() {
      return fake.threads;
    },
    getState() {
      return { ...state };
    },
    setPage(page: number) {
      state.page = page;
      fake.setPageCalls.push(page);
    },
    setScale(scale: number) {
      state.scale = scale;
    },
    subscribe() {
      return () => {};
    },
  });
  Object.defineProperty(el, "scale", {
    configurable: true,
    get: () => state.scale,
    set: (value: number) => {
      state.scale = value;
    },
  });
  Object.defineProperty(el, "rotation", {
    configurable: true,
    get: () => state.rotation,
    set: (value: number) => {
      state.rotation = value;
    },
  });
  return fake;
}

function createHost(overrides: Partial<PluginHostContext> & {
  bridge?: (method: string, ...args: unknown[]) => Promise<unknown>;
} = {}) {
  const calls: Array<{ method: string; args: unknown[] }> = [];
  const shortcuts: string[] = [];
  const dirtyDocs: string[] = [];
  const host: PluginHostContext = {
    locale: "zh-CN",
    themeMode: "dark",
    shortcuts: ["Mod-p", "Mod-s", "Mod-w", "Mod-t", "Mod-Shift-f"],
    bridgeCall: async <T = unknown>(method: string, ...args: unknown[]) => {
      calls.push({ method, args });
      if (overrides.bridge) return (await overrides.bridge(method, ...args)) as T;
      return null as T;
    },
    resolveAssetUrl: (assetId: string) => `mygo://asset/${assetId.toLowerCase()}`,
    uploadAsset: async () => ({ assetId: "", mediaType: "" }),
    searchDocuments: async () => [],
    openDocument: async () => {},
    notifyDirty: (docId: string) => dirtyDocs.push(docId),
    emitHostShortcut: (shortcut: string) => shortcuts.push(shortcut),
    ...overrides,
  };
  return { host, calls, shortcuts, dirtyDocs };
}

const PDF_SHA = "a".repeat(64);
const ANN_SHA = "b".repeat(64);

function basePayload(overrides: Record<string, unknown> = {}) {
  return {
    has_document: true,
    tab_id: "tab-pdf",
    doc_id: "doc-pdf",
    title: "Paper",
    doc_type: "file",
    mime_type: "application/pdf",
    filename: "paper.pdf",
    object_id: PDF_SHA,
    object_url: `mygo://asset/${PDF_SHA}`,
    object_ready: true,
    view_mode: "view",
    scroll_top: 0,
    rev: 1,
    content_hash: `sha256:${PDF_SHA}`,
    ...overrides,
  } as never;
}

test("pdf plugin registration, resources and configuration match host contract", async () => {
  const ids = listBuiltinPlugins().map((p) => p.id);
  assert.deepEqual(ids, ["kdoc", "markdown", "drawing", "pdf", "file", "placeholder"]);
  assert.equal(
    matchDocumentPlugin({
      doc_id: "pdf",
      title: "PDF",
      doc_type: "file",
      mime_type: "application/pdf",
    }).id,
    "pdf",
  );
  assert.equal(
    matchDocumentPlugin({
      doc_id: "docx",
      title: "DOCX",
      doc_type: "file",
      mime_type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
    }).id,
    "file",
  );
  assert.equal(
    isPdfDescriptor({ doc_id: "p", title: "p", doc_type: "file", mime_type: "application/pdf" }),
    true,
  );
  assert.equal(
    isPdfDescriptor({ doc_id: "p", title: "p", doc_type: "file", mime_type: "text/plain" }),
    false,
  );
  assert.equal(
    isPdfDescriptor({ doc_id: "p", title: "p", doc_type: "file", filename: "scan.PDF" }),
    true,
  );

  const plugin = await loadDocumentPluginById("pdf");
  assert.equal(plugin.id, "pdf");
  assert.equal(plugin.capabilities.editable, false);
  assert.equal(plugin.capabilities.supportsConflictMerge, true);
  assert.equal(plugin.capabilities.supportsAnchorJump, true);
  assert.equal(plugin.match({ doc_id: "p", title: "p", doc_type: "file", mime_type: "application/pdf" }), true);

  const resources = pdfJsResources(PDFJS_STATIC_BASE);
  assert.equal(resources.workerSrc, "mygo://localhost/pdfjs/pdf.worker.min.mjs");
  assert.equal(resources.cMapUrl, "mygo://localhost/pdfjs/cmaps/");
  assert.equal(resources.standardFontDataUrl, "mygo://localhost/pdfjs/standard_fonts/");
  assert.equal("wasmUrl" in resources, false);

  const { host, shortcuts } = createHost();
  const config = buildPdfViewerConfig(host, { theme: resolvePdfTheme(host) });
  assert.equal(config.persistence, "none");
  assert.equal(config.locale, "zh-CN");
  assert.equal(config.theme, "dark");
  const enConfig = buildPdfViewerConfig({ ...host, locale: "en-US" });
  assert.equal(enConfig.locale, "en-US");
  assert.equal(resolvePdfLocale({ ...host, locale: "" }), "zh-CN");
  const features = config.features as Record<string, boolean>;
  assert.equal(features.pageEditing, false);
  assert.equal(features.watermarks, false);
  assert.equal(features.dragAndDrop, false);
  assert.equal(features.annotations, true);
  assert.equal(features.comments, true);
  assert.equal(features.outline, true);
  assert.equal(features.thumbnails, true);
  assert.equal(features.documentInfo, true);
  assert.equal(features.zoom, true);
  assert.equal(features.rotation, true);
  const layout = config.layout as Record<string, unknown>;
  assert.equal(layout.header, false);
  const toolbar = config.toolbar as Record<string, unknown>;
  assert.equal(toolbar.openFile, false);
  assert.equal(toolbar.modeSwitcher, false);
  assert.equal(toolbar.themeToggle, false);
  assert.equal(toolbar.saveExport, false);
  const layoutMode = config.layoutMode as {
    layout: string;
    header?: { visible?: boolean; modes?: string[]; buttons?: string[] };
    modes?: { preview?: { toolbar?: Array<{ key?: string; children?: Array<{ key?: string }> }> } };
  };
  assert.equal(layoutMode.layout, "full");
  assert.equal(layoutMode.header?.visible, false);
  assert.deepEqual(layoutMode.header?.modes, ["preview"]);
  assert.deepEqual(layoutMode.header?.buttons, []);
  const previewKeys = (layoutMode.modes?.preview?.toolbar ?? []).flatMap((item) =>
    item.children ? item.children.map((c) => c.key) : [item.key],
  );
  assert.ok(previewKeys.includes("sidebar"));
  assert.ok(previewKeys.includes("zoomControls"));
  assert.ok(previewKeys.includes("annotations"));
  assert.ok(previewKeys.includes("info"));
  assert.equal(previewKeys.includes("openLocal"), false);
  assert.equal(previewKeys.includes("openRemote"), false);
  assert.equal(previewKeys.includes("fullScreen"), false);
  assert.deepEqual(config.ignoredShortcuts, [...host.shortcuts]);
  assert.equal(JSON.stringify(config).includes("pdf_tools_bg.wasm"), false);
  (config.onHostShortcut as (s: string, e: KeyboardEvent) => void)("Mod-s", {} as KeyboardEvent);
  assert.deepEqual(shortcuts, ["Mod-s"]);
  assert.equal(resolvePdfTheme({ ...host, themeMode: "light" }), "light");
  assert.equal(resolvePdfTheme({ ...host, themeMode: "system" }, true), "dark");
  assert.equal(parsePageAnchor("page_3"), 3);
  assert.equal(parsePageAnchor("#page_7"), 7);
  assert.equal(parsePageAnchor("slide_2"), null);
});

test("pdf plugin loads Range asset URL, resources, sidecar, theme, view state and anchors", async () => {
  const fake = createFakeViewer();
  const resourceCalls: unknown[] = [];
  const fetchUrls: string[] = [];
  const sidecar = {
    version: "1.0",
    annotations: [
      { id: "a1", pageIndex: 0, type: "highlight", metadata: { createdAt: 1, content: "saved" } },
    ],
  };
  const plugin = createPdfPlugin({
    debounceMs: 10,
    loadModule: async () =>
      ({
        setPdfJsResources: (opts: unknown) => resourceCalls.push(opts),
      }) as PdfViewerModuleLike,
    createViewer: () => fake.el,
    fetchImpl: async (url: string) => {
      fetchUrls.push(url);
      return {
        ok: true,
        status: 200,
        json: async () => sidecar,
      } as unknown as Response;
    },
  });
  const { host } = createHost();
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, host);

  assert.equal(resourceCalls.length, 1);
  assert.deepEqual(resourceCalls[0], {
    workerSrc: "mygo://localhost/pdfjs/pdf.worker.min.mjs",
    cMapUrl: "mygo://localhost/pdfjs/cmaps/",
    standardFontDataUrl: "mygo://localhost/pdfjs/standard_fonts/",
    cMapPacked: true,
    tools: {
      wasmUrl: "mygo://localhost/pdfjs/pdf_tools_bg.wasm",
      workerUrl: "mygo://localhost/pdfjs/pdf-tools-worker.js",
    },
  });
  const initialConfig = fake.configs[0] as Record<string, unknown>;
  assert.equal(initialConfig.persistence, "none");
  assert.equal(initialConfig.locale, "zh-CN");
  assert.equal(initialConfig.theme, "dark");
  assert.deepEqual(initialConfig.ignoredShortcuts, [...host.shortcuts]);

  // Native theme/locale updates reconfigure the mounted viewer live.
  (host as unknown as { locale: string; themeMode: string }).locale = "en-US";
  (host as unknown as { locale: string; themeMode: string }).themeMode = "light";
  instance.applyHostPreferences?.({ locale: "en-US", themeMode: "light" });
  const updatedConfig = fake.configs[fake.configs.length - 1] as Record<string, unknown>;
  assert.equal(updatedConfig.locale, "en-US");
  assert.equal(updatedConfig.theme, "light");
  (host as unknown as { locale: string; themeMode: string }).locale = "zh-CN";
  (host as unknown as { locale: string; themeMode: string }).themeMode = "dark";

  await instance.load(
    basePayload({
      sidecars: {
        annotations: {
          object_id: ANN_SHA,
          filename: "annotations.json",
          mime_type: "application/json",
        },
      },
      view_state: { page: 3, zoom: 1.5, rotation: 90 },
    }),
  );
  assert.deepEqual(fake.loadedUrls, [`mygo://asset/${PDF_SHA}`]);
  assert.deepEqual(fetchUrls, [`mygo://asset/${ANN_SHA}`]);
  assert.deepEqual(fake.importedData, [sidecar]);
  assert.equal(fake.state.page, 3);
  assert.equal(fake.state.scale, 1.5);
  assert.equal(fake.state.rotation, 90);

  // Anchor #page_N overrides persisted page on open.
  await instance.load(
    basePayload({
      anchor: "#page_2",
      view_state: { page: 4, zoom: 1.25 },
    }),
  );
  assert.equal(fake.state.page, 2);
  assert.equal(fake.state.scale, 1.25);
  assert.equal(instance.scrollToAnchor!("page_5"), true);
  assert.equal(fake.state.page, 5);
  assert.equal(instance.scrollToAnchor!("bogus"), false);

  // Zoom/page view state is exposed to Go for tab-state persistence.
  const viewState = instance.getViewState();
  assert.equal(viewState.page, 5);
  assert.equal(viewState.zoom, 1.25);
  instance.unmount();
  container.remove();
});

test("pdf plugin displays a clear no-text-layer notice for scanned PDFs", async () => {
  const fake = createFakeViewer();
  const plugin = createPdfPlugin({
    loadModule: async () => ({}) as PdfViewerModuleLike,
    createViewer: () => fake.el,
  });
  const { host } = createHost();
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, host);

  await instance.load(basePayload({ no_text_layer: true }));
  const notice = container.querySelector("[data-testid='pdf-no-text-layer-notice']") as HTMLElement | null;
  assert.ok(notice, "expected no-text-layer notice element");
  assert.equal(notice!.hidden, false);
  assert.ok((notice!.textContent ?? "").includes("OCR"));
  assert.ok((notice!.textContent ?? "").includes("扫描"));

  await instance.load(basePayload({ no_text_layer: false }));
  const hiddenNotice = container.querySelector("[data-testid='pdf-no-text-layer-notice']") as HTMLElement | null;
  assert.equal(hiddenNotice!.hidden, true);
  instance.unmount();
  container.remove();
});

test("pdf plugin debounces exportData on annotation/comment changes and flushes/acks dirty state", async () => {
  const fake = createFakeViewer();
  const plugin = createPdfPlugin({
    debounceMs: 15,
    loadModule: async () => ({}) as PdfViewerModuleLike,
    createViewer: () => fake.el,
  });
  const { host, dirtyDocs } = createHost();
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, host);
  await instance.load(basePayload());

  fake.annotations.push({
    id: "a1",
    pageIndex: 0,
    type: "highlight",
    metadata: { createdAt: 10, content: "note" },
  });
  fake.emit("annotation:added");
  fake.emit("annotation:updated");
  fake.threads.push({
    id: "a1",
    targetAnnotationId: "a1",
    comments: [{ id: "c1", content: { text: "comment" } }],
  });
  fake.emit("comment:added");
  assert.deepEqual(dirtyDocs, ["doc-pdf", "doc-pdf", "doc-pdf"]);
  // Synchronous probe already carries a usable PdfData snapshot.
  const probeBefore = instance.probeDirty();
  assert.equal(probeBefore.dirty, true);
  assert.equal(probeBefore.dirty_payload?.kind, "pdf_annotations");
  const snapshot = probeBefore.dirty_payload?.pdf_annotations as {
    annotations: Array<{ id: string; commentThread?: { comments: unknown[] } }>;
  };
  assert.equal(snapshot.annotations[0].id, "a1");
  assert.equal(snapshot.annotations[0].commentThread?.comments.length, 1);

  await wait(50);
  assert.equal(fake.exportDataCalls, 1, "multiple changes coalesce into one debounced exportData");
  const probe = instance.probeDirty();
  assert.equal(probe.dirty, true);
  assert.equal(probe.edit_seq, 3);
  assert.equal(probe.page, 1);
  assert.equal(probe.zoom, 1);

  const flushed = await instance.flush();
  assert.ok(flushed);
  assert.equal(flushed!.kind, "pdf_annotations");
  assert.equal((flushed!.pdf_annotations as { version: string }).version, "1.0");
  instance.ackSaved({ doc_id: "doc-pdf", edit_seq: probe.edit_seq, rev: 2 });
  assert.equal(instance.probeDirty().dirty, false);

  // New edits arriving after ack remain dirty and older acks are ignored.
  fake.emit("annotation:removed");
  const probe2 = instance.probeDirty();
  assert.equal(probe2.dirty, true);
  assert.equal(probe2.edit_seq, probe.edit_seq + 1);
  instance.ackSaved({ doc_id: "doc-pdf", edit_seq: probe.edit_seq, rev: 3 });
  assert.equal(instance.probeDirty().dirty, true);
  instance.ackSaved({ doc_id: "doc-pdf", edit_seq: probe2.edit_seq, rev: 4 });
  assert.equal(instance.probeDirty().dirty, false);

  // Helper snapshot builder merges comment threads into annotation entries.
  const built = buildPdfDataFromViewer(fake.el, "paper.pdf");
  assert.equal((built.annotations as Array<Record<string, unknown>>).length, 1);
  instance.unmount();
  container.remove();
});

test("pdf plugin lazy asset fetch waits for progress/ready and supports cancel", async () => {
  const fake = createFakeViewer();
  let fetchPolls = 0;
  const { host, calls } = createHost({
    bridge: async (method) => {
      if (method === "HostBridge.FetchNodeAsset") {
        return {
          node_id: "doc-pdf",
          state: "fetching",
          bytes_downloaded: 50,
          total_bytes: 100,
        };
      }
      if (method === "HostBridge.GetAssetFetchStatus") {
        fetchPolls += 1;
        if (fetchPolls >= 1) {
          return {
            node_id: "doc-pdf",
            state: "ready",
            object_ready: true,
            bytes_downloaded: 100,
            total_bytes: 100,
          };
        }
        return { node_id: "doc-pdf", state: "fetching", bytes_downloaded: 60, total_bytes: 100 };
      }
      return null;
    },
  });
  const plugin = createPdfPlugin({
    pollMs: 5,
    loadModule: async () => ({}) as PdfViewerModuleLike,
    createViewer: () => fake.el,
  });
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, host);
  const loadPromise = instance.load(basePayload({ object_ready: false }));
  await wait(2);
  assert.equal(fake.loadedUrls.length, 0, "must not load PDF before Lazy Asset Fetch is ready");
  assert.ok(container.querySelector("[data-testid='pdf-lazy-fetch']"));
  await loadPromise;
  assert.ok(
    calls.some((c) => c.method === "HostBridge.FetchNodeAsset"),
    "FetchNodeAsset should be invoked",
  );
  assert.deepEqual(fake.loadedUrls, [`mygo://asset/${PDF_SHA}`]);
  instance.unmount();
  container.remove();

  // Cancel path.
  const fake2 = createFakeViewer();
  const cancelHost = createHost({
    bridge: async (method) => {
      if (method === "HostBridge.FetchNodeAsset") return { state: "fetching", bytes_downloaded: 10, total_bytes: 100 };
      if (method === "HostBridge.GetAssetFetchStatus") return { state: "fetching", bytes_downloaded: 10, total_bytes: 100 };
      return null;
    },
  });
  const plugin2 = createPdfPlugin({
    pollMs: 5,
    loadModule: async () => ({}) as PdfViewerModuleLike,
    createViewer: () => fake2.el,
  });
  const container2 = win.document.createElement("div");
  win.document.body.appendChild(container2);
  const instance2 = await plugin2.mount(container2 as unknown as HTMLElement, cancelHost.host);
  const load2 = instance2.load(basePayload({ object_ready: false }));
  await wait(3);
  const cancelBtn = container2.querySelector("[data-testid='pdf-lazy-cancel']") as HTMLElement | null;
  assert.ok(cancelBtn, "expected lazy fetch cancel button");
  cancelBtn!.click();
  await load2;
  assert.equal(fake2.loadedUrls.length, 0);
  assert.ok(cancelHost.calls.some((c) => c.method === "HostBridge.CancelNodeAssetFetch"));
  assert.ok((container2.textContent ?? "").includes("取消"));
  instance2.unmount();
  container2.remove();
});

test("pdf plugin routes host shortcuts via onHostShortcut and renders per-item conflict decisions", async () => {
  const fake = createFakeViewer();
  const plugin = createPdfPlugin({
    loadModule: async () => ({}) as PdfViewerModuleLike,
    createViewer: () => fake.el,
  });
  const { host, shortcuts } = createHost();
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, host);
  const config = fake.configs[0] as Record<string, unknown>;
  assert.deepEqual(config.ignoredShortcuts, [...host.shortcuts]);
  const onHostShortcut = config.onHostShortcut as (s: string, e: KeyboardEvent) => void;
  onHostShortcut("Mod-p", {} as KeyboardEvent);
  onHostShortcut("Mod-w", {} as KeyboardEvent);
  assert.deepEqual(shortcuts, ["Mod-p", "Mod-w"]);

  const localData = {
    version: "1.0",
    annotations: [
      {
        id: "tie",
        pageIndex: 0,
        type: "text",
        metadata: { createdAt: 100, updatedAt: 200, content: "local" },
        commentThread: {
          id: "tie",
          targetAnnotationId: "tie",
          comments: [{ id: "c1", content: { text: "local comment" }, createdAt: 1, updatedAt: 5 }],
        },
      },
      {
        id: "newer",
        pageIndex: 0,
        type: "highlight",
        metadata: { createdAt: 1, updatedAt: 10, content: "local old" },
      },
    ],
  };
  const remoteData = {
    version: "1.0",
    annotations: [
      {
        id: "tie",
        pageIndex: 0,
        type: "text",
        metadata: { createdAt: 100, updatedAt: 200, content: "remote" },
        commentThread: {
          id: "tie",
          targetAnnotationId: "tie",
          comments: [{ id: "c1", content: { text: "remote comment" }, createdAt: 1, updatedAt: 5 }],
        },
      },
      {
        id: "newer",
        pageIndex: 0,
        type: "highlight",
        metadata: { createdAt: 1, updatedAt: 20, content: "remote new" },
      },
    ],
  };
  const mergedHelper = mergePdfAnnotationsData(localData, remoteData, {
    "annotation:tie": "remote",
    "comment:c1": "remote",
  });
  assert.equal(mergedHelper.conflicts.length, 0);
  const helperAnns = mergedHelper.merged.annotations as Array<Record<string, unknown>>;
  assert.equal(
    (helperAnns.find((a) => a.id === "newer")!.metadata as Record<string, unknown>).content,
    "remote new",
  );

  const payload = {
    conflict_merge: {
      conflict_id: "c-pdf",
      node_id: "doc-pdf",
      kind: "content",
      doc_type: "file",
      file: {
        annotations_only: true,
        payload_conflict: false,
        annotations_merge: {
          local_count: 2,
          remote_count: 1,
          merged_count: 2,
          merged: {
            version: "1.0",
            annotations: [
              {
                id: "tie",
                metadata: { content: "local" },
                commentThread: {
                  id: "tie",
                  targetAnnotationId: "tie",
                  comments: [{ id: "c1", content: { text: "local comment" } }],
                },
              },
            ],
            templates: [],
          },
          conflicts: [
            {
              kind: "annotation",
              id: "tie",
              local: { id: "tie", metadata: { content: "local" } },
              remote: { id: "tie", metadata: { content: "remote" } },
              default_choice: "local",
            },
            {
              kind: "comment",
              id: "c1",
              target_annotation_id: "tie",
              local: { id: "c1", content: { text: "local comment" } },
              remote: { id: "c1", content: { text: "remote comment" } },
              default_choice: "local",
            },
          ],
        },
      },
    },
  };
  await instance.renderConflict!(payload as never);
  const panel = container.querySelector("[data-testid='pdf-conflict-panel']") as unknown as HTMLElement;
  assert.ok(panel);
  assert.equal(panel.hidden, false);
  assert.equal(panel.querySelectorAll(".gota-pdf-conflict-row").length, 2);
  const rows = Array.from(panel.querySelectorAll(".gota-pdf-conflict-row"));
  (rows[0].querySelector("button[data-choice='remote']") as HTMLElement).click();
  (rows[1].querySelector("button[data-choice='remote']") as HTMLElement).click();
  const result = instance.getConflictResult!() as {
    conflict_id: string;
    merged_pdf_annotations: {
      annotations: Array<{
        metadata: { content: string };
        commentThread: { comments: Array<{ content: { text: string } }> };
      }>;
    };
  };
  assert.equal(result.conflict_id, "c-pdf");
  const mergedAnn = result.merged_pdf_annotations.annotations[0];
  assert.equal(mergedAnn.metadata.content, "remote");
  assert.equal(mergedAnn.commentThread.comments[0].content.text, "remote comment");

  instance.unmount();
  container.remove();
});

test("pdf plugin explicit export annotated PDF action sends bytes through HostBridge", async () => {
  const fake = createFakeViewer();
  const pdfBytes = new Uint8Array([0x25, 0x50, 0x44, 0x46, 0x2d, 0x31, 0x2e, 0x37, 0x0a]);
  fake.exportPdfImpl = async () => pdfBytes;
  const plugin = createPdfPlugin({
    loadModule: async () => ({}) as PdfViewerModuleLike,
    createViewer: () => fake.el,
  });
  const { host, calls } = createHost({
    bridge: async (method) => {
      if (method === "HostBridge.ExportAnnotatedPDF") {
        return { out_path: "/tmp/paper-annotated.pdf", byte_size: pdfBytes.length };
      }
      return null;
    },
  });
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, host);
  await instance.load(basePayload());
  assert.equal(container.querySelector("[data-testid='pdf-toolbar']"), null);
  assert.equal(container.querySelector("[data-testid='pdf-export-annotated']"), null);
  await (instance as { exportAnnotatedPDF?: () => Promise<void> }).exportAnnotatedPDF?.();
  for (let i = 0; i < 20; i += 1) {
    if (calls.some((c) => c.method === "HostBridge.ExportAnnotatedPDF")) break;
    await wait(10);
  }
  const exportCall = calls.find((c) => c.method === "HostBridge.ExportAnnotatedPDF");
  assert.ok(exportCall, "expected ExportAnnotatedPDF bridge call");
  const req = exportCall!.args[0] as { doc_id: string; data_base64: string; filename: string };
  assert.equal(req.doc_id, "doc-pdf");
  assert.equal(req.filename, "paper.pdf");
  const decoded = Buffer.from(req.data_base64, "base64");
  assert.deepEqual([...decoded], [...pdfBytes]);
  assert.equal(fake.exportPdfCalls, 1);
  await wait(10);
  const status = container.querySelector("[data-testid='pdf-status']") as unknown as HTMLElement;
  assert.ok((status.textContent ?? "").includes("已导出"));
  const config = fake.configs[0] as Record<string, unknown>;
  const annotationsConfig = config.annotations as Record<string, unknown>;
  assert.equal(annotationsConfig.autoSave, false);
  const features = config.features as Record<string, unknown>;
  assert.equal(features.dragAndDrop, false);
  instance.unmount();
  container.remove();
});

test("pdf plugin constrains viewer host height so virtual scrolling stays active", async () => {
  const fake = createFakeViewer();
  const plugin = createPdfPlugin({
    loadModule: async () => ({}) as PdfViewerModuleLike,
    createViewer: () => fake.el,
  });
  const { host } = createHost();
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, host);
  const root = container.querySelector(".gota-pdf-plugin") as unknown as HTMLElement;
  const viewerHost = container.querySelector(".gota-pdf-viewer-host") as unknown as HTMLElement;
  assert.ok(root);
  assert.ok(viewerHost);
  assert.equal(root.style.height, "100%");
  assert.equal(root.style.minHeight, "0");
  assert.equal(root.style.overflow, "hidden");
  assert.equal(viewerHost.style.minHeight, "0");
  assert.equal(viewerHost.style.overflow, "hidden");
  assert.equal(viewerHost.style.flex, "1 1 0%");
  assert.equal(fake.el.style?.getPropertyValue?.("--pv-header-height"), "0px");
  assert.equal((fake.el as unknown as HTMLElement).getAttribute("compact"), "");
  assert.equal(fake.el.style?.getPropertyValue?.("--pv-toolbar-height"), "36px");
  assert.equal(fake.el.style?.getPropertyValue?.("--pv-button-size-md"), "28px");
  assert.equal(fake.el.style?.getPropertyValue?.("--pv-button-icon-size-md"), "15px");
  instance.unmount();
  container.remove();
});

test("pdf plugin injects flat compact chrome stylesheet into shadowRoot", async () => {
  const fake = createFakeViewer();
  const shadow = (fake.el as unknown as HTMLElement).attachShadow({ mode: "open" });
  const plugin = createPdfPlugin({
    loadModule: async () => ({}) as PdfViewerModuleLike,
    createViewer: () => fake.el,
  });
  const { host } = createHost();
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, host);
  const styleEl = shadow.querySelector('style[data-gota-chrome="1"]');
  assert.ok(styleEl);
  assert.ok((styleEl.textContent ?? "").includes("height: 36px;"));
  assert.ok((styleEl.textContent ?? "").includes(".toolbar-segment"));
  instance.unmount();
  container.remove();
});

test("pdf plugin omits in-plugin title toolbar and keeps updateTitle hook safe", async () => {
  const fake = createFakeViewer();
  const plugin = createPdfPlugin({
    loadModule: async () => ({}) as PdfViewerModuleLike,
    createViewer: () => fake.el,
  });
  const { host } = createHost();
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, host);
  await instance.load({
    has_document: true,
    tab_id: "tab-pdf-title",
    doc_id: "doc-pdf-title",
    title: "原始 PDF 标题",
    filename: "paper.pdf",
    doc_type: "file",
    mime_type: "application/pdf",
    object_id: "a".repeat(64),
    object_ready: true,
    view_mode: "view",
    scroll_top: 0,
    rev: 1,
    content_hash: "h1",
  });
  assert.equal(container.querySelector("[data-testid='pdf-title-input']"), null);
  assert.equal(container.querySelector("[data-testid='pdf-toolbar']"), null);
  const status = container.querySelector("[data-testid='pdf-status']") as unknown as HTMLElement;
  assert.equal(status.hidden, true);
  (instance as { updateTitle?: (title: string) => void }).updateTitle?.("左侧树改名 PDF");
  instance.unmount();
  container.remove();
});
