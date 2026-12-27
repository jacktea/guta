import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { Window } from "happy-dom";
import {
  createDrawingPlugin,
} from "../src/plugins/drawingPlugin.ts";
import {
  buildDesignerConfig,
  normalizeDrawingSchema,
  parseDrawingSchemaJson,
  parseSvgDimensions,
  prepareDrawingBundle,
  stripDrawingContentBoundsForExport,
  type DrawingDesignerElementLike,
  type DrawingDesignerModuleLike,
} from "../src/plugins/drawingShared.ts";
import { openEmbeddedDrawingEditor } from "../src/plugins/drawingEditorModal.ts";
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
    "DragEvent",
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
    const val =
      key === "window" ? win : (win as unknown as Record<string, unknown>)[key];
    if (val !== undefined) {
      Object.defineProperty(globalThis, key, {
        configurable: true,
        writable: true,
        value:
          typeof val === "function" && !/^[A-Z]/.test(key)
            ? val.bind(win)
            : val,
      });
    }
  }
});

after(() => {
  win.document.body.innerHTML = "";
});

interface FakeDesignerElement extends DrawingDesignerElementLike {
  emit(type: string, detail?: unknown): void;
  mounted: boolean;
}

function createFakeDesignerElement(
  svg = `<svg xmlns="http://www.w3.org/2000/svg" width="320" height="200" viewBox="0 0 320 200"><text>Hello</text></svg>`,
  options: { withShadowChrome?: boolean } = {},
): FakeDesignerElement {
  const node = win.document.createElement("div") as unknown as HTMLElement & {
    toSvg: () => Promise<string>;
    modelElements?: unknown[];
    viewSchema?: Record<string, unknown> | null;
    mounted: boolean;
    emit: (type: string, detail?: unknown) => void;
  };
  node.modelElements = [];
  node.viewSchema = null;
  node.mounted = false;
  node.toSvg = async () => svg;
  if (options.withShadowChrome) {
    const shadow = node.attachShadow({ mode: "open" });
    const commandBar = win.document.createElement("div");
    commandBar.className = "command-bar";
    const endGroup = win.document.createElement("div");
    endGroup.className = "command-group command-group-end";
    commandBar.appendChild(endGroup);
    shadow.appendChild(commandBar as unknown as Node);
  }
  node.emit = (type, detail) => {
    node.dispatchEvent(new win.CustomEvent(type, { detail: detail as unknown as object }) as unknown as Event);
  };
  return node as unknown as FakeDesignerElement;
}

function createFakeDesignerModule(
  options: { failPrepare?: boolean } = {},
): DrawingDesignerModuleLike {
  return {
    defineDrawingBoardDesigner() {},
    createEmptyViewSchema: () => ({
      schemaVersion: 1,
      settings: {
        background: "#ffffff",
        grid: { visible: true, size: 10, color: "#e5e7eb", snap: false },
      },
      elements: [],
      edges: [],
    }),
    prepareViewSchema: (raw) =>
      options.failPrepare
        ? { ok: false, error: { message: "bad schema" } }
        : { ok: true, schema: { ...raw, prepared: true } },
    async svgToPngBlob() {
      return new win.Blob([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], {
        type: "image/png",
      }) as unknown as Blob;
    },
  };
}

function createFakeHost(
  bridgeHandler: (method: string, ...args: unknown[]) => Promise<unknown>,
): { host: PluginHostContext; calls: Array<{ method: string; args: unknown[] }>; dirty: string[] } {
  const calls: Array<{ method: string; args: unknown[] }> = [];
  const dirty: string[] = [];
  const host: PluginHostContext = {
    locale: "zh-CN",
    themeMode: "system",
    shortcuts: [],
    bridgeCall: async <T = unknown>(method: string, ...args: unknown[]) => {
      calls.push({ method, args });
      return (await bridgeHandler(method, ...args)) as T;
    },
    resolveAssetUrl: (id) => `mygo://asset/${id}`,
    uploadAsset: async () => ({ assetId: "" }),
    searchDocuments: async () => [],
    openDocument: async () => {},
    notifyDirty: (docId) => dirty.push(docId),
    getScrollTop: () => 0,
  };
  return { host, calls, dirty };
}

test("drawing helpers parse SVG dimensions and prepare validated bundles", async () => {
  assert.deepEqual(parseSvgDimensions('<svg viewBox="0 0 640 480"></svg>'), {
    widthPx: 640,
    heightPx: 480,
  });
  assert.deepEqual(parseDrawingSchemaJson('{"schemaVersion":1,"elements":[],"edges":[]}'), {
    schemaVersion: 1,
    elements: [],
    edges: [],
  });
  assert.equal(parseDrawingSchemaJson("not json"), null);
  assert.equal(buildDesignerConfig("dark").theme.mode, "dark");
  assert.equal(buildDesignerConfig("dark", "en-US").locale, "en-US");
  assert.equal(buildDesignerConfig("dark").commandBar.density, "compact");

  const mod = createFakeDesignerModule();
  const patched = normalizeDrawingSchema(
    { schemaVersion: 1, elements: [], edges: [] },
    mod,
  );
  assert.ok(patched.settings && typeof patched.settings === "object");
  const preserved = normalizeDrawingSchema(
    { schemaVersion: 1, settings: { background: "#000000" }, elements: [], edges: [] },
    mod,
  );
  assert.deepEqual(preserved.settings, { background: "#000000" });

  const el = createFakeDesignerElement();
  el.viewSchema = { schemaVersion: 1, elements: [{ id: "e1", text: "Hello" }], edges: [] };
  const bundle = await prepareDrawingBundle(el, createFakeDesignerModule(), {
    title: "Board",
  });
  assert.equal(bundle.kind, "drawing_bundle");
  assert.equal(bundle.drawing_bundle.width_px, 320);
  assert.equal(bundle.drawing_bundle.height_px, 200);
  assert.ok(bundle.drawing_bundle.schema_json.includes('"prepared":true'));
  assert.ok(bundle.drawing_bundle.preview_svg.includes("<svg"));
  assert.ok(bundle.drawing_bundle.preview_png_base64);
  assert.equal(bundle.drawing_bundle.title, "Board");

  await assert.rejects(
    prepareDrawingBundle(el, createFakeDesignerModule({ failPrepare: true })),
    /bad schema/,
  );

  // Strip default contentBounds when exporting non-empty drawings so SVG bounds stay tight.
  const emptyWithBounds = {
    schemaVersion: 1,
    settings: { background: "#fff", contentBounds: { x: 0, y: 0, width: 640, height: 480 } },
    elements: [],
    edges: [],
  };
  assert.equal(stripDrawingContentBoundsForExport(emptyWithBounds), null);

  const nonEmptyWithBounds = {
    schemaVersion: 1,
    settings: { background: "#fff", contentBounds: { x: 0, y: 0, width: 640, height: 480 } },
    elements: [{ id: "e1" }],
    edges: [],
  };
  const stripped = stripDrawingContentBoundsForExport(nonEmptyWithBounds);
  assert.ok(stripped);
  assert.equal("contentBounds" in (stripped.settings as Record<string, unknown>), false);
  // Original schema must remain untouched.
  assert.ok("contentBounds" in nonEmptyWithBounds.settings);

  const elWithBounds = createFakeDesignerElement();
  elWithBounds.viewSchema = nonEmptyWithBounds;
  let sawCompact = false;
  const compactBundle = await prepareDrawingBundle(elWithBounds, createFakeDesignerModule(), {
    renderCompactSvg: (compactSchema) => {
      sawCompact = !("contentBounds" in (compactSchema.settings as Record<string, unknown>));
      return '<svg xmlns="http://www.w3.org/2000/svg" width="344" height="727" viewBox="-20 -20 344 727"></svg>';
    },
  });
  assert.equal(sawCompact, true);
  assert.equal(compactBundle.drawing_bundle.width_px, 344);
  assert.equal(compactBundle.drawing_bundle.height_px, 727);
});

test("drawing plugin lazy-loads designer, probes dirty canvas and flushes bundle", async () => {
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  let loadCount = 0;
  const fakeEl = createFakeDesignerElement();
  const plugin = createDrawingPlugin({
    loadDesigner: async () => {
      loadCount += 1;
      return createFakeDesignerModule();
    },
    createDesignerElement: () => fakeEl,
  });
  const { host, calls, dirty } = createFakeHost(async (method) => {
    if (method === "HostBridge.GetDrawingSchema") {
      return {
        doc_id: "doc-draw",
        schema_json: '{"schemaVersion":1,"elements":[{"id":"e1","text":"Start"}],"edges":[]}',
      };
    }
    if (method === "HostBridge.FlushActiveDocument") return { saved: true };
    return null;
  });
  try {
    const instance = await plugin.mount(container as unknown as HTMLElement, host);
    await instance.load({
      has_document: true,
      tab_id: "tab-draw",
      doc_id: "doc-draw",
      title: "Board",
      doc_type: "drawing",
      mime_type: "application/vnd.drawing-board.view+json",
      filename: "board.drawing.json",
      object_id: "a".repeat(64),
      object_url: `mygo://asset/${"a".repeat(64)}`,
      object_ready: true,
      view_mode: "view",
      scroll_top: 0,
      rev: 1,
      content_hash: `sha256:${"a".repeat(64)}`,
    });
    assert.equal(loadCount, 1);
    assert.deepEqual(fakeEl.modelElements, []);
    assert.equal(
      (fakeEl.viewSchema as { elements?: unknown[] } | null)?.elements?.length,
      1,
    );
    assert.equal(instance.probeDirty().dirty, false);

    // Native theme/locale updates reconfigure the mounted designer live.
    (host as unknown as { locale: string; themeMode: string }).locale = "en-US";
    (host as unknown as { locale: string; themeMode: string }).themeMode = "dark";
    instance.applyHostPreferences?.({ locale: "en-US", themeMode: "dark" });
    const updatedConfig = fakeEl.config as { locale?: string; theme?: { mode?: string } };
    assert.equal(updatedConfig.locale, "en-US");
    assert.equal(updatedConfig.theme?.mode, "dark");

    fakeEl.viewSchema = {
      schemaVersion: 1,
      elements: [{ id: "e2", text: "Edited" }],
      edges: [],
    };
    fakeEl.emit("schema-change", { schema: fakeEl.viewSchema, reason: "user" });
    const probe = instance.probeDirty();
    assert.equal(probe.dirty, true);
    assert.equal(probe.edit_seq, 1);
    assert.equal(probe.doc_type, "drawing");
    assert.deepEqual(dirty, ["doc-draw"]);

    const flushed = await instance.flush();
    assert.ok(flushed);
    assert.equal(flushed?.kind, "drawing_bundle");
    const bundle = flushed?.drawing_bundle as Record<string, unknown>;
    assert.equal(bundle.width_px, 320);
    assert.equal(bundle.height_px, 200);
    assert.ok(String(bundle.preview_svg).includes("<svg"));
    assert.ok(String(bundle.schema_json).includes("Edited"));
    assert.ok(typeof bundle.preview_png_base64 === "string");

    instance.ackSaved({
      doc_id: "doc-draw",
      edit_seq: 1,
      rev: 2,
      content_hash: `sha256:${"b".repeat(64)}`,
    });
    assert.equal(instance.probeDirty().dirty, false);
    assert.ok(calls.some((c) => c.method === "HostBridge.GetDrawingSchema"));
    assert.equal(container.querySelector("[data-testid='drawing-save-button']"), null);
    assert.equal(container.querySelector(".guta-drawing-toolbar"), null);
    instance.unmount();
  } finally {
    container.remove();
  }
});

test("drawing plugin removes shell border radius, saves latest schema-change payload, and supports title editing", async () => {
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const fakeEl = createFakeDesignerElement(
    `<svg xmlns="http://www.w3.org/2000/svg" width="320" height="200" viewBox="0 0 320 200"></svg>`,
    { withShadowChrome: true },
  );
  const renamed: Array<{ docId: string; title: string }> = [];
  const plugin = createDrawingPlugin({
    loadDesigner: async () => createFakeDesignerModule(),
    createDesignerElement: () => fakeEl,
  });
  const { host } = createFakeHost(async (method) => {
    if (method === "HostBridge.GetDrawingSchema") {
      return {
        schema_json: JSON.stringify({
          schemaVersion: 1,
          settings: { background: "#ffffff" },
          elements: [],
          edges: [],
        }),
      };
    }
    return null;
  });
  host.renameNode = async (docId: string, title: string) => {
    renamed.push({ docId, title });
  };
  try {
    const instance = await plugin.mount(container as unknown as HTMLElement, host);
    await instance.load({
      has_document: true,
      tab_id: "tab-draw-2",
      doc_id: "doc-draw-2",
      title: "初始画板",
      doc_type: "drawing",
      view_mode: "view",
      scroll_top: 0,
      rev: 1,
      content_hash: `sha256:${"a".repeat(64)}`,
    });

    // Upstream @drawing-board/designer ships without outer border/radius by default;
    // standalone host no longer injects redundant border-reset CSS overrides.
    assert.equal(fakeEl.shadowRoot?.querySelector('style[data-guta-drawing-standalone="1"]'), null);
    assert.ok(fakeEl.shadowRoot?.querySelector('style[data-guta-theme="1"]'));

    // Simulate real @drawing-board/designer behavior: getter `viewSchema` stays
    // at initial input while edits arrive via `schema-change` event detail.
    const latestEdited = {
      schemaVersion: 1,
      settings: { background: "#ffffff" },
      elements: [{ id: "node-1", text: "LatestFromEvent" }],
      edges: [],
    };
    fakeEl.hasUnsavedChanges = true;
    fakeEl.emit("schema-change", { schema: latestEdited, reason: "user-command" });

    const flushed = await instance.flush();
    assert.ok(flushed);
    const bundle = flushed?.drawing_bundle as Record<string, unknown>;
    assert.ok(String(bundle.schema_json).includes("LatestFromEvent"));

    // After ackSaved, stale designer.hasUnsavedChanges must not re-dirty unchanged schema.
    instance.ackSaved({
      doc_id: "doc-draw-2",
      edit_seq: 1,
      rev: 2,
      content_hash: `sha256:${"c".repeat(64)}`,
    });
    assert.equal(instance.probeDirty().dirty, false);

    // In-plugin title toolbar is removed; title is edited in the native breadcrumb bar.
    assert.equal(container.querySelector("[data-testid='drawing-title-input']"), null);
    assert.equal(container.querySelector(".guta-drawing-toolbar"), null);
    (instance as { updateTitle?: (title: string) => void }).updateTitle?.("树重命名画板");
    const flushedAfterRename = await instance.flush();
    assert.equal(flushedAfterRename, null);

    instance.unmount();
  } finally {
    container.remove();
  }
});

test("drawing plugin renders dual-SVG conflict view with three resolution actions", async () => {
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const localSVG = "1".repeat(64);
  const remoteSVG = "2".repeat(64);
  const plugin = createDrawingPlugin({
    loadDesigner: async () => createFakeDesignerModule(),
    createDesignerElement: () => createFakeDesignerElement(),
  });
  const { host, calls } = createFakeHost(async (method) => {
    if (method === "HostBridge.ResolveConflictAction") return { id: "doc-draw" };
    if (method === "HostBridge.GetActiveDocument") return { has_document: false };
    return null;
  });
  try {
    const instance = await plugin.mount(container as unknown as HTMLElement, host);
    await instance.load({
      has_document: true,
      tab_id: "conflict_c1",
      doc_id: "doc-draw",
      title: "冲突合并: Board",
      doc_type: "drawing",
      view_mode: "conflict",
      scroll_top: 0,
      rev: 1,
      content_hash: "sha256:x",
      conflict_merge: {
        conflict_id: "c1",
        node_id: "doc-draw",
        kind: "content",
        doc_type: "drawing",
        local: { id: "doc-draw", title: "Local Board", sidecars: { preview_svg: { object_id: localSVG } } },
        remote: { id: "doc-draw", title: "Remote Board", sidecars: { preview_svg: { object_id: remoteSVG } } },
        drawing: {
          local_preview_svg_object_id: localSVG,
          remote_preview_svg_object_id: remoteSVG,
          dual_svg_compare: true,
        },
      },
    });
    const view = container.querySelector("[data-testid='drawing-conflict-view']");
    assert.ok(view, `expected conflict view, html=${container.innerHTML}`);
    const localImg = container.querySelector(
      "[data-testid='drawing-conflict-local'] img",
    ) as unknown as HTMLImageElement | null;
    const remoteImg = container.querySelector(
      "[data-testid='drawing-conflict-remote'] img",
    ) as unknown as HTMLImageElement | null;
    assert.ok(localImg && remoteImg);
    assert.equal(localImg.getAttribute("src"), `mygo://asset/${localSVG}`);
    assert.equal(remoteImg.getAttribute("src"), `mygo://asset/${remoteSVG}`);

    const clickAndWait = async (selector: string) => {
      const btn = container.querySelector(selector) as unknown as HTMLElement | null;
      assert.ok(btn, `missing ${selector}`);
      btn.click();
      await new Promise((resolve) => setTimeout(resolve, 10));
    };
    await clickAndWait("[data-testid='drawing-conflict-keep-local']");
    await clickAndWait("[data-testid='drawing-conflict-take-remote']");
    await clickAndWait("[data-testid='drawing-conflict-save-copy']");
    const actions = calls
      .filter((c) => c.method === "HostBridge.ResolveConflictAction")
      .map((c) => c.args);
    assert.deepEqual(actions, [
      ["c1", "keep_local"],
      ["c1", "take_remote"],
      ["c1", "save_as_copy"],
    ]);
    const result = instance.getConflictResult?.() as unknown as {
      conflict_id: string;
      action: string;
    } | null;
    assert.equal(result?.conflict_id, "c1");
    assert.equal(result?.action, "save_as_copy");
    instance.unmount();
  } finally {
    container.remove();
  }
});

test("drawing plugin renders graceful message when remote conflict SVG unavailable", async () => {
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const plugin = createDrawingPlugin({
    loadDesigner: async () => createFakeDesignerModule(),
    createDesignerElement: () => createFakeDesignerElement(),
  });
  const { host } = createFakeHost(async () => null);
  try {
    const instance = await plugin.mount(container as unknown as HTMLElement, host);
    await instance.load({
      has_document: true,
      tab_id: "conflict_c2",
      doc_id: "doc-draw",
      title: "冲突合并: Board",
      doc_type: "drawing",
      view_mode: "conflict",
      scroll_top: 0,
      rev: 1,
      content_hash: "sha256:y",
      conflict_merge: {
        conflict_id: "c2",
        node_id: "doc-draw",
        kind: "content",
        doc_type: "drawing",
        local: { id: "doc-draw", title: "Local", sidecars: { preview_svg: { object_id: "1".repeat(64) } } },
        remote: { id: "doc-draw", title: "Remote", sidecars: { preview_svg: { object_id: "2".repeat(64) } } },
        drawing: {
          local_preview_svg_object_id: "1".repeat(64),
          remote_preview_svg_object_id: "2".repeat(64),
          remote_preview_svg_available: false,
          remote_preview_svg_error: "fetch failed",
          dual_svg_compare: true,
        },
      },
    });
    const remoteSide = container.querySelector(
      "[data-testid='drawing-conflict-remote']",
    ) as unknown as HTMLElement | null;
    assert.ok(remoteSide);
    assert.equal(remoteSide.querySelector("img"), null);
    assert.ok((remoteSide.textContent ?? "").includes("fetch failed"));
    instance.unmount();
  } finally {
    container.remove();
  }
});

test("embedded drawing modal uses minimal Shadow DOM chrome and close-to-save semantics", async () => {
  let failSave = false;
  const { host, calls } = createFakeHost(async (method) => {
    if (method === "HostBridge.GetEmbeddedDrawing") {
      return {
        available: true,
        drawing_id: "drw_1",
        version: 1,
        title: "Embedded",
        schema_json: '{"schemaVersion":1,"elements":[],"edges":[]}',
      };
    }
    if (method === "HostBridge.SaveEmbeddedDrawing") {
      if (failSave) throw new Error("disk full");
      return { drawing_id: "drw_1", version: 2, title: "Embedded v2", width_px: 320, height_px: 200 };
    }
    return null;
  });

  // 1) Closing without changes does not create an empty revision.
  const unchangedEl = createFakeDesignerElement(undefined, { withShadowChrome: true });
  const unchangedPromise = openEmbeddedDrawingEditor(
    host,
    { mode: "edit", blockId: "blk_1", drawingId: "drw_1", version: 1, title: "Embedded" },
    {
      hostDocId: "doc-kdoc",
      loadDesigner: async () => createFakeDesignerModule(),
      createDesignerElement: () => unchangedEl,
    },
  );
  await new Promise((resolve) => setTimeout(resolve, 20));
  assert.ok(win.document.querySelector("[data-testid='guta-embedded-drawing-modal']"));
  assert.equal(win.document.querySelector(".guta-embedded-drawing-toolbar"), null);
  assert.ok(unchangedEl.shadowRoot?.querySelector("style[data-guta-chrome='true']"));
  const closeBtn1 = unchangedEl.shadowRoot?.querySelector(
    "[data-testid='drawing-close-btn']",
  ) as unknown as HTMLButtonElement | null;
  const dirtyBadge1 = unchangedEl.shadowRoot?.querySelector(
    "[data-testid='drawing-unsaved-badge']",
  ) as unknown as HTMLElement | null;
  assert.ok(closeBtn1 && dirtyBadge1);
  assert.equal(dirtyBadge1.hidden, true);
  assert.ok(
    (unchangedEl.viewSchema as { settings?: unknown } | null)?.settings,
    "expected missing settings to be normalized",
  );
  closeBtn1.click();
  assert.equal(await unchangedPromise, null);
  assert.equal(calls.some((c) => c.method === "HostBridge.SaveEmbeddedDrawing"), false);

  // 2) Dirty edits show badge, save failure displays error + discard, retry via close saves.
  failSave = true;
  const editedEl = createFakeDesignerElement(undefined, { withShadowChrome: true });
  const editedPromise = openEmbeddedDrawingEditor(
    host,
    { mode: "edit", blockId: "blk_1", drawingId: "drw_1", version: 1, title: "Embedded" },
    {
      hostDocId: "doc-kdoc",
      loadDesigner: async () => createFakeDesignerModule(),
      createDesignerElement: () => editedEl,
    },
  );
  await new Promise((resolve) => setTimeout(resolve, 20));
  const updatedSchema = {
    schemaVersion: 1,
    settings: { background: "#ffffff", grid: { visible: true, size: 10, color: "#e5e7eb", snap: false } },
    elements: [{ id: "e1", text: "Updated" }],
    edges: [],
  };
  editedEl.viewSchema = updatedSchema;
  editedEl.emit("schema-change", { schema: updatedSchema, reason: "user" });
  const dirtyBadge2 = editedEl.shadowRoot?.querySelector(
    "[data-testid='drawing-unsaved-badge']",
  ) as unknown as HTMLElement;
  assert.equal(dirtyBadge2.hidden, false);

  const closeBtn2 = editedEl.shadowRoot?.querySelector(
    "[data-testid='drawing-close-btn']",
  ) as unknown as HTMLButtonElement;
  closeBtn2.click();
  await new Promise((resolve) => setTimeout(resolve, 20));
  const errorBanner = win.document.querySelector(
    "[data-testid='embedded-drawing-error-banner']",
  ) as unknown as HTMLElement;
  assert.equal(errorBanner.hidden, false);
  assert.ok((errorBanner.textContent ?? "").includes("disk full"));
  assert.ok(win.document.querySelector("[data-testid='embedded-drawing-discard-btn']"));

  // Retry close once save succeeds.
  failSave = false;
  closeBtn2.click();
  const result = await editedPromise;
  assert.deepEqual(result, { drawingId: "drw_1", version: 2, title: "Embedded v2" });
  const saveCall = calls.filter((c) => c.method === "HostBridge.SaveEmbeddedDrawing").at(-1);
  assert.ok(saveCall);
  const payload = saveCall.args[0] as Record<string, unknown>;
  assert.equal(payload.host_doc_id, "doc-kdoc");
  assert.equal(payload.drawing_id, "drw_1");
  assert.equal(payload.version, 0);
  assert.ok(String(payload.schema_json).includes('"prepared":true'));
  assert.ok(String(payload.preview_svg).includes("<svg"));
  assert.ok(typeof payload.preview_png_base64 === "string");
  assert.equal(payload.width_px, 320);
  assert.equal(payload.height_px, 200);
  assert.equal(win.document.querySelector("[data-testid='guta-embedded-drawing-modal']"), null);
});
