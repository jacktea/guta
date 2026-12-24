import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { Window } from "happy-dom";
import React, { act } from "react";
import { createRoot } from "react-dom/client";
import { App } from "../src/editorApp.ts";
import type { PluginHostContext } from "../src/plugins/types.ts";
import {
  clearPluginCacheForTests,
  listBuiltinPlugins,
  loadDocumentPluginById,
  loadDocumentPluginForNode,
  matchDocumentPlugin,
  registerDocumentPlugin,
} from "../src/plugins/registry.ts";
import {
  IFRAME_DEFAULT_SANDBOX,
  buildIframePluginUrl,
  createIframeEnvelope,
  createIframePlugin,
  isIframeHostMode,
  parseIframeEnvelope,
} from "../src/plugins/iframeAdapter.ts";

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
  (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;
});

after(() => {
  win.document.body.innerHTML = "";
});

async function wait(ms: number) {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, ms));
  });
}

test("plugin registry matches document types and lazily loads built-in plugins", async () => {
  clearPluginCacheForTests();
  assert.deepEqual(
    listBuiltinPlugins().map((p) => p.id),
    ["kdoc", "markdown", "drawing", "pdf", "file", "placeholder"],
  );
  assert.equal(matchDocumentPlugin({ doc_id: "a", title: "A" }).id, "kdoc");
  assert.equal(
    matchDocumentPlugin({ doc_id: "b", title: "B", doc_type: "kdoc" }).id,
    "kdoc",
  );
  assert.equal(
    matchDocumentPlugin({ doc_id: "c", title: "C", doc_type: "markdown" }).id,
    "markdown",
  );
  assert.equal(
    matchDocumentPlugin({ doc_id: "d", title: "D", doc_type: "drawing" }).id,
    "drawing",
  );
  assert.equal(
    matchDocumentPlugin({
      doc_id: "e",
      title: "E",
      doc_type: "file",
      mime_type: "application/pdf",
    }).id,
    "pdf",
  );
  assert.equal(
    matchDocumentPlugin({
      doc_id: "f",
      title: "F",
      doc_type: "file",
      mime_type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
    }).id,
    "file",
  );

  const kdoc = await loadDocumentPluginById("kdoc");
  assert.equal(kdoc.id, "kdoc");
  assert.equal(kdoc.capabilities.editable, true);
  assert.equal(kdoc.capabilities.supportsConflictMerge, true);
  assert.equal(kdoc.match({ doc_id: "a", title: "A", doc_type: "kdoc" }), true);
  assert.equal(kdoc.match({ doc_id: "b", title: "B", doc_type: "markdown" }), false);

  const markdown = await loadDocumentPluginForNode({
    doc_id: "c",
    title: "C",
    doc_type: "markdown",
  });
  assert.equal(markdown.id, "markdown");
  assert.equal(markdown.match({ doc_id: "c", title: "C", doc_type: "markdown" }), true);
});

test("iframe adapter builds host=parent URLs and validates message envelopes", () => {
  assert.equal(isIframeHostMode("?host=parent"), true);
  assert.equal(isIframeHostMode("?host=other"), false);
  assert.equal(isIframeHostMode(""), false);
  assert.equal(
    buildIframePluginUrl("mygo://plugin/demo/index.html"),
    "mygo://plugin/demo/index.html?host=parent",
  );
  assert.equal(
    buildIframePluginUrl("mygo://plugin/demo/index.html?mode=view#top"),
    "mygo://plugin/demo/index.html?mode=view&host=parent#top",
  );

  for (const type of [
    "ready",
    "open",
    "dirty",
    "save",
    "error",
    "shortcut",
    "resize",
  ] as const) {
    const env = createIframeEnvelope(type, { ok: true }, "req-1");
    assert.deepEqual(parseIframeEnvelope(env), env);
  }
  assert.equal(
    parseIframeEnvelope({ channel: "other", type: "ready" }),
    null,
  );
  assert.equal(
    parseIframeEnvelope({ channel: "gota-plugin", type: "bogus" }),
    null,
  );
  assert.equal(parseIframeEnvelope("nope"), null);

  const posted: unknown[] = [];
  const adapter = createIframePlugin({
    id: "external",
    src: "mygo://plugin/external/index.html",
  });
  assert.equal(adapter.id, "external");
  assert.equal(IFRAME_DEFAULT_SANDBOX, "allow-scripts allow-same-origin");
  assert.equal(adapter.capabilities.editable, true);
  assert.equal(
    "postMessage" in { postMessage: (msg: unknown) => posted.push(msg) },
    true,
  );
});

test("App routes kdoc and non-kdoc nodes to matching plugins", async () => {
  const markdownPayload = {
    has_document: true,
    tab_id: "tab-md",
    doc_id: "doc-md",
    title: "Notes",
    doc_type: "markdown",
    mime_type: "text/markdown",
    filename: "notes.md",
    object_id: "a".repeat(64),
    object_url: `mygo://asset/${"a".repeat(64)}`,
    object_ready: true,
    view_mode: "view",
    scroll_top: 0,
    rev: 1,
    content_hash: `sha256:${"a".repeat(64)}`,
  };
  const kdocPayload = {
    has_document: true,
    tab_id: "tab-k",
    doc_id: "doc-k",
    title: "KDoc",
    doc_type: "kdoc",
    view_mode: "view",
    scroll_top: 0,
    rev: 1,
    content_hash: "sha256:k",
    kdoc: {
      schema: "kdoc",
      version: 1,
      type: "document",
      content: [
        {
          type: "paragraph",
          id: "p1",
          content: [{ type: "text", text: "Routed KDoc body" }],
        },
      ],
    },
  };
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string) => {
      if (method === "HostBridge.GetActiveDocument") return markdownPayload;
      if (method === "HostBridge.SampleAssetSHA256") return "c".repeat(64);
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await wait(120);
    const placeholder = container.querySelector(
      "[data-plugin-id='markdown']",
    ) as unknown as HTMLElement | null;
    assert.ok(placeholder, `expected markdown plugin, html=${container.innerHTML}`);
    assert.equal(container.querySelector(".gota-markdown-toolbar"), null);
    assert.ok(container.querySelector(".gota-markdown-plugin .cm-editor"));
    assert.ok(container.querySelector("[data-testid='markdown-preview-pane']"));
    assert.equal(container.querySelector(".ProseMirror"), null);

    await act(async () => {
      (
        win as unknown as {
          __gotaHost: { applyHostDocument: (p: unknown) => boolean };
        }
      ).__gotaHost.applyHostDocument(kdocPayload);
    });
    await wait(140);
    assert.equal(
      (container.querySelector(".gota-editor-host") as unknown as HTMLElement).dataset
        .docType,
      "kdoc",
    );
    assert.ok(container.querySelector(".ProseMirror"));
    assert.ok((container.textContent ?? "").includes("Routed KDoc body"));
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("Lazy Asset Fetch progress view supports cancel and ready fallback", async () => {
  const unreadyPayload = {
    has_document: true,
    tab_id: "tab-pdf",
    doc_id: "doc-pdf",
    title: "Big PDF",
    doc_type: "file",
    mime_type: "application/pdf",
    filename: "big.pdf",
    object_id: "b".repeat(64),
    object_url: `mygo://asset/${"b".repeat(64)}`,
    object_ready: false,
    view_mode: "view",
    scroll_top: 0,
    rev: 1,
    content_hash: "sha256:b",
  };
  const calls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      calls.push({ method, args });
      if (method === "HostBridge.GetActiveDocument") return unreadyPayload;
      if (method === "HostBridge.FetchNodeAsset") {
        return {
          node_id: "doc-pdf",
          object_id: "b".repeat(64),
          state: "fetching",
          bytes_downloaded: 25,
          total_bytes: 100,
          progress: 0.25,
        };
      }
      if (method === "HostBridge.GetAssetFetchStatus") {
        return {
          node_id: "doc-pdf",
          state: "fetching",
          bytes_downloaded: 50,
          total_bytes: 100,
          progress: 0.5,
        };
      }
      if (method === "HostBridge.CancelNodeAssetFetch") return null;
      if (method === "HostBridge.SampleAssetSHA256") return "c".repeat(64);
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await wait(120);
    const lazy = container.querySelector(
      "[data-testid='lazy-asset-fetch']",
    ) as HTMLElement | null;
    assert.ok(lazy, `expected lazy asset progress view, html=${container.innerHTML}`);
    assert.ok((container.textContent ?? "").includes("Lazy Asset Fetch"));
    assert.ok((container.textContent ?? "").includes("big.pdf"));
    assert.equal(
      container.querySelector(".gota-plugin-placeholder"),
      null,
      "file plugin must not mount before asset is ready",
    );
    const fetchCall = calls.find((c) => c.method === "HostBridge.FetchNodeAsset");
    assert.ok(fetchCall);
    assert.deepEqual(fetchCall!.args, ["doc-pdf"]);

    const cancelBtn = container.querySelector(
      "[data-testid='lazy-asset-cancel']",
    ) as HTMLElement | null;
    assert.ok(cancelBtn);
    await act(async () => {
      cancelBtn!.click();
      await wait(20);
    });
    const cancelCall = calls.find(
      (c) => c.method === "HostBridge.CancelNodeAssetFetch",
    );
    assert.ok(cancelCall, "expected cancel bridge call");
    assert.deepEqual(cancelCall!.args, ["doc-pdf"]);
    assert.ok((container.textContent ?? "").includes("已取消"));
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
  }

  // Ready fallback: after fetch completes the host re-fetches the payload and mounts the plugin.
  let activeCalls = 0;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string) => {
      if (method === "HostBridge.GetActiveDocument") {
        activeCalls += 1;
        return activeCalls === 1
          ? unreadyPayload
          : { ...unreadyPayload, object_ready: true };
      }
      if (method === "HostBridge.FetchNodeAsset") {
        return { node_id: "doc-pdf", state: "ready", object_ready: true };
      }
      if (method === "HostBridge.SampleAssetSHA256") return "c".repeat(64);
      return null;
    },
  };
  const container2 = win.document.createElement("div");
  win.document.body.appendChild(container2);
  const root2 = createRoot(container2 as unknown as HTMLElement);
  try {
    await act(async () => {
      root2.render(React.createElement(App));
    });
    await wait(180);
    assert.ok(
      container2.querySelector("[data-plugin-id='pdf']"),
      `expected pdf plugin after ready, html=${container2.innerHTML}`,
    );
    const pdfHostEl = container2.querySelector(".gota-editor-host") as unknown as HTMLElement;
    const pdfContainerEl = container2.querySelector(".gota-plugin-container") as unknown as HTMLElement;
    assert.equal(pdfHostEl.dataset.pluginId, "pdf");
    assert.equal(pdfContainerEl.dataset.pluginId, "pdf");
    assert.equal(pdfContainerEl.style.minHeight, "");
    assert.equal(container2.querySelector("[data-testid='lazy-asset-fetch']"), null);
  } finally {
    await act(async () => {
      root2.unmount();
    });
    container2.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("global file drop is routed by the host to Go import bridge", async () => {
  const payload = {
    has_document: true,
    tab_id: "tab-a",
    doc_id: "doc-a",
    title: "Alpha",
    doc_type: "kdoc",
    view_mode: "view",
    scroll_top: 0,
    rev: 1,
    content_hash: "sha256:a",
    kdoc: {
      schema: "kdoc",
      version: 1,
      type: "document",
      content: [
        { type: "paragraph", id: "p1", content: [{ type: "text", text: "Drop target" }] },
      ],
    },
  };
  const calls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      calls.push({ method, args });
      if (method === "HostBridge.GetActiveDocument") return payload;
      if (method === "HostBridge.BeginDroppedFileUpload") {
        return { upload_id: "drop_sess_1", filename: "drop.md", media_type: "text/markdown" };
      }
      if (method === "HostBridge.AppendDroppedFileChunk") {
        return { upload_id: "drop_sess_1", bytes_received: 9 };
      }
      if (method === "HostBridge.FinishDroppedFileUpload") return { node_ids: ["new"], errors: [] };
      if (method === "HostBridge.CancelDroppedFileUpload") return null;
      if (method === "HostBridge.SampleAssetSHA256") return "c".repeat(64);
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await wait(120);
    const hostEl = container.querySelector(".gota-editor-host") as unknown as HTMLElement;
    assert.ok(hostEl);
    const file = new win.File(["# Dropped"], "drop.md", {
      type: "text/markdown",
    });
    const ev = new win.Event("drop", { bubbles: true, cancelable: true });
    Object.defineProperty(ev, "dataTransfer", {
      value: { files: [file], types: ["Files"] },
    });
    await act(async () => {
      hostEl.dispatchEvent(ev as unknown as Event);
      await wait(60);
    });
    assert.equal(ev.defaultPrevented, true);
    const beginCall = calls.find(
      (c) => c.method === "HostBridge.BeginDroppedFileUpload",
    );
    const appendCall = calls.find(
      (c) => c.method === "HostBridge.AppendDroppedFileChunk",
    );
    const finishCall = calls.find(
      (c) => c.method === "HostBridge.FinishDroppedFileUpload",
    );
    assert.ok(beginCall, `expected BeginDroppedFileUpload, calls=${JSON.stringify(calls)}`);
    assert.ok(appendCall, `expected AppendDroppedFileChunk, calls=${JSON.stringify(calls)}`);
    assert.ok(finishCall, `expected FinishDroppedFileUpload, calls=${JSON.stringify(calls)}`);
    assert.equal(calls.some((c) => c.method === "HostBridge.ImportDroppedFiles"), false);
    assert.deepEqual(beginCall!.args[0], { filename: "drop.md", media_type: "text/markdown" });
    const chunk = appendCall!.args[0] as { upload_id: string; data_base64: string };
    assert.equal(chunk.upload_id, "drop_sess_1");
    assert.ok(chunk.data_base64.length > 0);
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("App wires host preferences into plugin host context and live updates", async () => {
  const captured: { host: PluginHostContext | null } = { host: null };
  const preferenceUpdates: Array<{ locale: string; themeMode: string; effectiveThemeMode?: string }> = [];
  registerDocumentPlugin({
    id: "prefs-probe",
    match: (node) => (node.doc_type ?? "") === "prefs-probe",
    load: async () => ({
      id: "prefs-probe",
      match: (node) => (node.doc_type ?? "") === "prefs-probe",
      capabilities: { editable: false, supportsConflictMerge: false, supportsAnchorJump: false },
      async mount(_container, host) {
        captured.host = host;
        return {
          async load() {},
          probeDirty: () => ({ doc_id: "", dirty: false, edit_seq: 0, scroll_top: 0 }),
          async flush() { return null; },
          ackSaved() {},
          getViewState: () => ({}),
          applyHostPreferences(prefs) { preferenceUpdates.push(prefs); },
          unmount() {},
        };
      },
    }),
  });
  const probePayload = {
    has_document: true,
    tab_id: "tab-probe",
    doc_id: "doc-probe",
    title: "Probe",
    doc_type: "prefs-probe",
    view_mode: "view",
    scroll_top: 0,
    rev: 1,
    content_hash: "sha256:probe",
  };
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string) => {
      if (method === "HostBridge.GetHostPreferences") {
        return { locale: "en-US", theme_mode: "dark" };
      }
      if (method === "HostBridge.GetActiveDocument") return probePayload;
      if (method === "HostBridge.SampleAssetSHA256") return "c".repeat(64);
      return null;
    },
  };
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);
  try {
    await act(async () => {
      root.render(React.createElement(App));
    });
    await wait(140);
    assert.ok(captured.host, `expected probe plugin to mount, html=${container.innerHTML}`);
    assert.equal(captured.host.locale, "en-US");
    assert.equal(captured.host.themeMode, "dark");

    await act(async () => {
      win.dispatchEvent(
        new win.CustomEvent("gota:host-preferences", {
          detail: { locale: "zh-CN", theme_mode: "light" },
        }) as never,
      );
      await wait(20);
    });
    assert.equal(captured.host.locale, "zh-CN");
    assert.equal(captured.host.themeMode, "light");
    assert.equal(preferenceUpdates.length, 1);
    assert.equal(preferenceUpdates[0].locale, "zh-CN");
    assert.equal(preferenceUpdates[0].themeMode, "light");
    assert.equal(preferenceUpdates[0].effectiveThemeMode, "light");
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("iframe adapter mount enforces sandbox and exchanges ready/open/dirty/save/error/shortcut/resize envelopes", async () => {
  const adapter = createIframePlugin({
    id: "external",
    src: "mygo://plugin/external/index.html?mode=edit",
    timeoutMs: 50,
  });
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const origCreate = win.document.createElement.bind(win.document);
  const posted: Array<Record<string, unknown>> = [];
  const fakeWindow = {
    postMessage: (msg: unknown) => posted.push(msg as Record<string, unknown>),
  } as unknown as Window;
  (win.document as unknown as { createElement: typeof win.document.createElement }).createElement = ((tag: string) => {
    const el = origCreate(tag);
    if (String(tag).toLowerCase() === "iframe") {
      Object.defineProperty(el, "contentWindow", {
        value: fakeWindow,
        configurable: true,
      });
    }
    return el;
  }) as typeof win.document.createElement;

  const notified: string[] = [];
  const shortcuts: string[] = [];
  const host: PluginHostContext = {
    locale: "zh-CN",
    themeMode: "system",
    shortcuts: [],
    bridgeCall: async <T = unknown>() => null as T,
    resolveAssetUrl: (id: string) => `mygo://asset/${id}`,
    uploadAsset: async () => ({ assetId: "" }),
    searchDocuments: async () => [],
    openDocument: async () => {},
    notifyDirty: (docId: string) => notified.push(docId),
    emitHostShortcut: (shortcut: string) => shortcuts.push(shortcut),
  };
  let instance: Awaited<ReturnType<typeof adapter.mount>> | null = null;
  const sendFromChild = (envelope: unknown) => {
    const ev = new win.MessageEvent("message", { data: envelope });
    Object.defineProperty(ev, "source", { value: fakeWindow, configurable: true });
    win.dispatchEvent(ev as never);
  };
  try {
    const mountPromise = adapter.mount(container as unknown as HTMLElement, host);
    await Promise.resolve();
    const iframe = container.querySelector("iframe") as unknown as HTMLIFrameElement;
    assert.ok(iframe);
    assert.equal(iframe.getAttribute("sandbox"), "allow-scripts allow-same-origin");
    assert.equal(
      iframe.getAttribute("src"),
      "mygo://plugin/external/index.html?mode=edit&host=parent",
    );
    sendFromChild(createIframeEnvelope("ready", { plugin: "external" }));
    instance = await mountPromise;

    await instance!.load({
      has_document: true,
      tab_id: "tab-ext",
      doc_id: "ext-doc",
      title: "External Doc",
      doc_type: "file",
      mime_type: "application/pdf",
      filename: "a.pdf",
      object_url: `mygo://asset/${"a".repeat(64)}`,
      object_ready: true,
      view_mode: "view",
      scroll_top: 0,
      rev: 1,
      content_hash: "sha256:a",
    });
    const openMsg = posted.find((m) => m.type === "open");
    assert.ok(openMsg, "expected open envelope");
    assert.equal(
      (openMsg!.payload as Record<string, unknown>).doc_id,
      "ext-doc",
    );

    sendFromChild(
      createIframeEnvelope("dirty", {
        doc_id: "ext-doc",
        dirty: true,
        edit_seq: 2,
        scroll_top: 12,
      }),
    );
    assert.deepEqual(notified, ["ext-doc"]);
    assert.equal(instance!.probeDirty().dirty, true);
    assert.equal(instance!.probeDirty().edit_seq, 2);

    sendFromChild(createIframeEnvelope("resize", { width: 640, height: 480 }));
    assert.equal(iframe.style.height, "480px");
    assert.equal(iframe.style.width, "640px");

    sendFromChild(createIframeEnvelope("shortcut", { shortcut: "Mod-s" }));
    assert.deepEqual(shortcuts, ["Mod-s"]);

    const flushPromise = instance!.flush();
    await Promise.resolve();
    const saveMsg = [...posted].reverse().find((m) => m.type === "save");
    assert.ok(saveMsg, "expected save envelope");
    sendFromChild(
      createIframeEnvelope(
        "save",
        { kind: "pdf_annotations", pdf_annotations: { version: 1 } },
        String(saveMsg!.requestId ?? ""),
      ),
    );
    const flushed = await flushPromise;
    assert.deepEqual(flushed, {
      kind: "pdf_annotations",
      pdf_annotations: { version: 1 },
    });

    const flushPromise2 = instance!.flush();
    await Promise.resolve();
    const saveMsg2 = [...posted].reverse().find((m) => m.type === "save");
    sendFromChild(
      createIframeEnvelope(
        "error",
        { message: "boom" },
        String(saveMsg2!.requestId ?? ""),
      ),
    );
    assert.equal(await flushPromise2, null);
  } finally {
    instance?.unmount();
    (win.document as unknown as { createElement: typeof win.document.createElement }).createElement = origCreate;
    container.remove();
  }
});

test("unknown doc_type falls back to placeholder plugin and renders payload/sidecars/meta safely", async () => {
  clearPluginCacheForTests();
  const reg = matchDocumentPlugin({
    doc_id: "doc-mystery",
    title: "Future Mindmap",
    doc_type: "mindmap.v2",
    mime_type: "application/x-mindmap+json",
    filename: "map.mindmap.json",
  });
  assert.equal(reg.id, "placeholder");

  const plugin = await loadDocumentPluginForNode({
    doc_id: "doc-mystery",
    title: "Future Mindmap",
    doc_type: "mindmap.v2",
  });
  assert.equal(plugin.id, "placeholder");
  assert.equal(plugin.capabilities.editable, false);

  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const instance = await plugin.mount(container as unknown as HTMLElement, {
    locale: "zh-CN",
    themeMode: "light",
    shortcuts: [],
    bridgeCall: async <T>() => null as T,
    resolveAssetUrl: (id) => `mygo://asset/${id}`,
    uploadAsset: async () => ({ assetId: "a".repeat(64) }),
    searchDocuments: async () => [],
    openDocument: async () => {},
    notifyDirty: () => {},
  });
  try {
    await instance.load({
      has_document: true,
      tab_id: "tab-mystery",
      doc_id: "doc-mystery",
      title: "Future Mindmap",
      doc_type: "mindmap.v2",
      mime_type: "application/x-mindmap+json",
      filename: "map.mindmap.json",
      object_id: "f".repeat(64),
      object_url: `mygo://asset/${"f".repeat(64)}`,
      object_ready: true,
      payload: {
        object_id: "f".repeat(64),
        filename: "map.mindmap.json",
        mime_type: "application/x-mindmap+json",
        byte_size: 42,
        schema_version: 2,
      },
      sidecars: {
        thumbnail: {
          object_id: "e".repeat(64),
          mime_type: "image/png",
          byte_size: 128,
        },
      },
      meta: { layout: "radial" },
      view_mode: "view",
      scroll_top: 0,
      rev: 1,
      content_hash: `sha256:${"f".repeat(64)}`,
    });
    const text = container.textContent ?? "";
    assert.ok(text.includes("Future Mindmap"));
    assert.ok(text.includes("mindmap.v2"));
    assert.ok(text.includes("f".repeat(64)));
    assert.ok(text.includes("thumbnail"));
    assert.ok(text.includes("radial"));
    assert.equal(instance.probeDirty().dirty, false);
    assert.equal(await instance.flush(), null);
  } finally {
    instance.unmount();
    container.remove();
  }
});
