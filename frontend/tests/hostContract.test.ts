import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { Window } from "happy-dom";
import React from "react";
import { createRoot } from "react-dom/client";
import { act } from "react";
import { KdocEditor } from "@docfabric/kdoc-editor-bundle";
import {
  isSafeExternalImageSrc,
  isSafeRenderImageSrc,
} from "@docfabric/kdoc-editor-bundle/renderer";
import {
  GOTA_ALLOWED_IMAGE_SCHEMES,
  GOTA_HOST_SHORTCUTS,
  GOTA_IMAGE_SOURCE_MODE,
  GOTA_INSERT_KINDS,
  createGotaResourceAdapter,
  createSpikeSampleDocument,
  isValidDrawingId,
} from "../src/editorConfig.ts";
import {
  createEditorHostController,
  fetchDrawingPreviewViaBridge,
  uploadAssetViaBridge,
  type EditorHandleLike,
} from "../src/editorHost.ts";
import { App } from "../src/editorApp.ts";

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

test("asset-only policy allows mygo://asset/<sha256> and blocks illegal schemes", async () => {
  const validSha =
    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855";
  const adapter = createGotaResourceAdapter();

  assert.equal(adapter.imageSourceMode, "asset-only");
  assert.deepEqual(adapter.allowedImageSchemes, ["mygo"]);

  const resolved = await adapter.resolveImage({ assetId: validSha });
  assert.equal(resolved.status, "ready");
  assert.equal(resolved.src, `mygo://asset/${validSha}`);

  const policy = {
    allowRelative: false,
    allowLoopbackHttp: false,
    allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
  };
  assert.equal(
    isSafeRenderImageSrc(`mygo://asset/${validSha}`, policy),
    `mygo://asset/${validSha}`,
  );
  assert.equal(isSafeRenderImageSrc("javascript:alert(1)", policy), null);
  assert.equal(isSafeRenderImageSrc("vbscript:msgbox(1)", policy), null);
  assert.equal(isSafeRenderImageSrc("file:///etc/passwd", policy), null);
  assert.equal(
    isSafeExternalImageSrc("data:image/png;base64,iVBORw0KGgo=", policy),
    null,
  );
  assert.equal(
    isSafeExternalImageSrc(`mygo://asset/${validSha}`, policy),
    `mygo://asset/${validSha}`,
  );

  // uploadImage without Go host bridge must reject instead of degrading to Base64
  await assert.rejects(
    adapter.uploadImage!(
      new File(["png"], "test.png", { type: "image/png" }),
    ),
    /Base64 fallback is disabled/,
  );

  // Invalid assetId must never downgrade to Base64 or succeed
  const badResolved = await adapter.resolveImage({ assetId: "../bad" });
  assert.equal(badResolved.status, "denied");
  assert.equal(badResolved.src, undefined);
});

test("KdocEditor consumes Mod-k for link dialog and routes host shortcuts via onHostShortcut", async () => {
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container as unknown as HTMLElement);

  const routed: string[] = [];
  const sampleSha =
    "2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae";
  const adapter = createGotaResourceAdapter();
  const sampleDoc = createSpikeSampleDocument(sampleSha);

  let ready = false;
  await act(async () => {
    root.render(
      React.createElement(KdocEditor, {
        defaultValue: sampleDoc,
        imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
        allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
        resourceAdapter: adapter,
        ignoredShortcuts: [...GOTA_HOST_SHORTCUTS],
        onHostShortcut: (shortcut) => {
          routed.push(shortcut);
        },
        onReady: () => {
          ready = true;
        },
      }),
    );
  });

  // Give ProseMirror / async image resolution microtasks a tick
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 40));
  });

  assert.equal(ready, true);
  const img = container.querySelector("img");
  assert.ok(img, "expected rendered <img> in KdocEditor");
  assert.equal(img.getAttribute("src"), `mygo://asset/${sampleSha}`);

  // Verify KdocEditor DOM blocks illegal schemes (javascript:, file:) under asset-only + mygo scheme policy
  await act(async () => {
    root.render(
      React.createElement(KdocEditor, {
        key: "illegal-img-check",
        defaultValue: {
          schema: "kdoc",
          version: 1,
          type: "document",
          content: [
            {
              type: "image",
              id: "bad-js-img",
              attrs: {
                src: "javascript:alert(1)",
                altText: "blocked js",
              },
            },
            {
              type: "image",
              id: "bad-file-img",
              attrs: {
                src: "file:///etc/passwd",
                altText: "blocked file",
              },
            },
          ],
        },
        imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
        allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
        resourceAdapter: adapter,
      }),
    );
  });
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 40));
  });
  const renderedSrcs = Array.from(container.querySelectorAll("img")).map((el) =>
    el.getAttribute("src"),
  );
  assert.ok(
    !renderedSrcs.some((src) => src?.startsWith("javascript:") || src?.startsWith("file:")),
    `illegal schemes leaked into KdocEditor DOM: ${JSON.stringify(renderedSrcs)}`,
  );

  // Restore sample doc for shortcut routing checks
  await act(async () => {
    root.render(
      React.createElement(KdocEditor, {
        key: "shortcut-check",
        defaultValue: sampleDoc,
        imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
        allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
        resourceAdapter: adapter,
        ignoredShortcuts: [...GOTA_HOST_SHORTCUTS],
        onHostShortcut: (shortcut) => {
          routed.push(shortcut);
        },
      }),
    );
  });
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 40));
  });

  const pm = container.querySelector(".ProseMirror") as HTMLElement | null;
  assert.ok(pm, "expected .ProseMirror editor element");
  pm.focus();

  const dispatchKey = (key: string, opts: { metaKey?: boolean; shiftKey?: boolean } = {}) => {
    const ev = new win.KeyboardEvent("keydown", {
      key,
      metaKey: opts.metaKey ?? true,
      shiftKey: opts.shiftKey ?? false,
      bubbles: true,
      cancelable: true,
    });
    pm.dispatchEvent(ev as unknown as Event);
  };

  await act(async () => {
    dispatchKey("p");
    dispatchKey("s");
    dispatchKey("w");
    dispatchKey("t");
    dispatchKey("f", { shiftKey: true });
    dispatchKey("k");
  });

  assert.deepEqual(routed, [
    "Mod-p",
    "Mod-s",
    "Mod-w",
    "Mod-t",
    "Mod-Shift-f",
  ]);

  // Mod-k should open the editor's link dialog without invoking onHostShortcut
  const dialogText = win.document.body.textContent ?? "";
  assert.ok(
    dialogText.includes("插入链接"),
    `expected Mod-k to open KdocEditor hyperlink dialog, body=${dialogText}`,
  );

  await act(async () => {
    root.unmount();
  });
  container.remove();
});

test("Gota insertKinds excludes drawingBlock while keeping image insertion", () => {
  const kinds = GOTA_INSERT_KINDS.map(([kind]) => kind);
  assert.ok(!kinds.includes("drawingBlock"), "drawingBlock must be hidden from insert menus");
  assert.ok(kinds.includes("image"));
  assert.ok(kinds.includes("image-upload"));
});

test("editor host controller tracks dirty state and clears only after confirmed ack", () => {
  const docA = createSpikeSampleDocument("a".repeat(64));
  const docB = {
    ...docA,
    content: [
      { type: "paragraph" as const, id: "p-b", content: [{ type: "text" as const, text: "Edited" }] },
    ],
  };
  const docC = {
    ...docA,
    content: [
      { type: "paragraph" as const, id: "p-c", content: [{ type: "text" as const, text: "Edited again" }] },
    ],
  };

  let liveKdoc: unknown = docA;
  let scrollTop = 0;
  const replaced: Array<{ next: unknown; options: unknown }> = [];
  const notified: string[] = [];
  const fakeEditor: EditorHandleLike = {
    getKdoc: () => liveKdoc,
    replaceDocument: (next, options) => {
      replaced.push({ next, options });
      liveKdoc = next;
      return true;
    },
  };

  const controller = createEditorHostController({
    getEditor: () => fakeEditor,
    getScrollTop: () => scrollTop,
    setScrollTop: (top) => {
      scrollTop = top;
    },
    notifyDirty: (docId) => {
      notified.push(docId);
    },
  });

  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha",
      view_mode: "editor",
      scroll_top: 120,
      rev: 1,
      content_hash: "sha256:alpha",
      kdoc: docA as unknown as Record<string, unknown>,
    }),
    true,
  );
  assert.equal(scrollTop, 120);
  assert.equal(replaced.length, 1);
  assert.deepEqual(replaced[0].options, {
    preserveSelection: false,
    addToHistory: false,
    emitUpdate: false,
  });
  assert.equal(controller.probe().dirty, false);
  assert.equal(controller.probe().doc_id, "doc-a");
  assert.deepEqual(controller.probe().kdoc, docA);

  // Simulate onKdocChange from live editor content.
  liveKdoc = docB;
  controller.handleKdocChange(docB);
  let probe = controller.probe();
  assert.equal(probe.dirty, true);
  assert.equal(probe.edit_seq, 1);
  assert.deepEqual(probe.kdoc, docB);
  assert.deepEqual(notified, ["doc-a"]);

  // A second edit before persistence advances the sequence; a stale ack must keep dirty.
  liveKdoc = docC;
  controller.handleKdocChange(docC);
  probe = controller.probe();
  assert.equal(probe.edit_seq, 2);
  notified.length = 0;
  controller.ackSaved({ doc_id: "doc-a", edit_seq: 1, rev: 2 });
  assert.equal(controller.probe().dirty, true);
  assert.deepEqual(notified, ["doc-a"], "stale ack should reschedule a dirty notification");

  // Ack matching latest edit clears dirty and records rev/content_hash.
  controller.ackSaved({
    doc_id: "doc-a",
    edit_seq: 2,
    rev: 3,
    content_hash: "sha256:beta",
  });
  assert.equal(controller.probe().dirty, false);
  assert.equal(controller.getSnapshot().rev, 3);
  assert.equal(controller.getSnapshot().content_hash, "sha256:beta");

  // Ack for a different document is ignored.
  controller.handleKdocChange();
  controller.ackSaved({ doc_id: "doc-other", edit_seq: 3, rev: 9 });
  assert.equal(controller.probe().dirty, true);

  controller.clearDocument();
  assert.equal(controller.getSnapshot().has_document, false);
  assert.equal(controller.probe().dirty, false);
  assert.equal(controller.probe().kdoc, null);
});

test("editor host controller defers document replace until editor is ready", () => {
  const doc = createSpikeSampleDocument("a".repeat(64));
  let editor: EditorHandleLike | null = null;
  const replaced: unknown[] = [];
  const controller = createEditorHostController({
    getEditor: () => editor,
    getScrollTop: () => 0,
    setScrollTop: () => undefined,
  });
  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha",
      view_mode: "editor",
      scroll_top: 0,
      rev: 1,
      content_hash: "sha256:alpha",
      kdoc: doc as unknown as Record<string, unknown>,
    }),
    false,
  );
  assert.equal(controller.probe().doc_id, "doc-a");
  assert.deepEqual(controller.probe().kdoc, doc);

  editor = {
    getKdoc: () => doc,
    replaceDocument: (next) => {
      replaced.push(next);
      return true;
    },
  };
  controller.noteEditorReady();
  assert.equal(replaced.length, 1);
  assert.equal(controller.probe().dirty, false);
});

test("uploadAssetViaBridge sends bytes to Go and never falls back to Base64", async () => {
  const bytes = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]);
  const file = new File([bytes], "pixel.png", { type: "image/png" });
  const sha = "b".repeat(64);
  const calls: Array<{ method: string; args: unknown[] }> = [];
  const call = async <T = unknown>(method: string, ...args: unknown[]): Promise<T> => {
    calls.push({ method, args });
    return {
      asset_id: sha,
      sha256: sha,
      media_type: "image/png",
      extension: "png",
      byte_size: bytes.length,
      deduped: false,
    } as T;
  };

  const uploaded = await uploadAssetViaBridge(call, file);
  assert.equal(uploaded.assetId, sha);
  assert.equal(uploaded.mediaType, "image/png");
  assert.equal(calls.length, 1);
  assert.equal(calls[0].method, "HostBridge.UploadAsset");
  const payload = calls[0].args[0] as {
    filename: string;
    media_type: string;
    data_base64: string;
  };
  assert.equal(payload.filename, "pixel.png");
  assert.equal(payload.media_type, "image/png");
  assert.equal(payload.data_base64, "iVBORw0KGgo=");

  const adapter = createGotaResourceAdapter({
    uploadAsset: async () => ({ assetId: sha.toUpperCase(), mediaType: "image/png" }),
  });
  const result = await adapter.uploadImage!(file);
  assert.equal(result.assetId, sha);
  assert.equal(result.assetVersion, 1);

  const badAdapter = createGotaResourceAdapter({
    uploadAsset: async () => ({
      assetId: "data:image/png;base64,iVBORw0KGgo=",
    }),
  });
  await assert.rejects(badAdapter.uploadImage!(file), /Invalid assetId/);
});

test("App reuses one editor instance across host document switches and restores scroll", async () => {
  const docA = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "para-a",
        content: [{ type: "text", text: "Alpha document body" }],
      },
    ],
  };
  const docB = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "para-b",
        content: [{ type: "text", text: "Beta document body" }],
      },
    ],
  };
  const payloadA = {
    has_document: true,
    tab_id: "tab-a",
    doc_id: "doc-a",
    title: "Alpha",
    view_mode: "editor" as const,
    scroll_top: 24,
    rev: 1,
    content_hash: "sha256:alpha",
    kdoc: docA,
  };
  const payloadB = {
    has_document: true,
    tab_id: "tab-b",
    doc_id: "doc-b",
    title: "Beta",
    view_mode: "editor" as const,
    scroll_top: 180,
    rev: 1,
    content_hash: "sha256:beta",
    kdoc: docB,
  };

  const bridgeCalls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      bridgeCalls.push({ method, args });
      if (method === "HostBridge.GetActiveDocument") return payloadA;
      if (method === "HostBridge.NotifyEditorDirty") return null;
      if (method === "HostBridge.UpdateTabScroll") return null;
      if (method === "HostBridge.OnWindowBlur") return {};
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
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 60));
    });

    assert.ok(container.querySelector(".ProseMirror"), "expected mounted editor");
    assert.ok(
      (container.textContent ?? "").includes("Alpha document body"),
      `expected Alpha doc in DOM, got ${container.textContent}`,
    );
    const hostApi = (win as unknown as { __gotaHost?: { probe: () => { doc_id: string; dirty: boolean } } }).__gotaHost;
    assert.ok(hostApi, "expected window.__gotaHost runtime contract");
    assert.equal(hostApi.probe().doc_id, "doc-a");
    assert.equal(hostApi.probe().dirty, false);

    const pmBefore = container.querySelector(".ProseMirror");
    const hostEl = container.querySelector(".gota-editor-host") as unknown as HTMLElement;
    assert.ok(pmBefore && hostEl);

    // Apply a host tab switch through the same editor instance (replaceDocument path).
    await act(async () => {
      (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost.applyHostDocument(payloadB);
      await new Promise((resolve) => setTimeout(resolve, 60));
    });
    const pmAfter = container.querySelector(".ProseMirror");
    assert.equal(pmAfter, pmBefore, "document switch must reuse the same editor instance");
    assert.ok(
      (container.textContent ?? "").includes("Beta document body"),
      `expected Beta doc in DOM, got ${container.textContent}`,
    );
    assert.equal(hostEl.scrollTop, 180, "switching tabs restores saved scroll position");

    // Switching back restores document A and its scroll offset.
    await act(async () => {
      (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost.applyHostDocument(payloadA);
      await new Promise((resolve) => setTimeout(resolve, 60));
    });
    assert.equal(container.querySelector(".ProseMirror"), pmBefore);
    assert.ok((container.textContent ?? "").includes("Alpha document body"));
    assert.equal(hostEl.scrollTop, 24);

    // Scroll events report through the host bridge contract.
    bridgeCalls.length = 0;
    hostEl.scrollTop = 96;
    await act(async () => {
      hostEl.dispatchEvent(new win.Event("scroll") as unknown as Event);
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
    const scrollCall = bridgeCalls.find((c) => c.method === "HostBridge.UpdateTabScroll");
    assert.ok(scrollCall, "scroll should notify HostBridge.UpdateTabScroll");
    assert.deepEqual(scrollCall.args, ["doc-a", 96]);

    // Diff view mode swaps to placeholder while keeping the editor mounted.
    await act(async () => {
      (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost.applyHostDocument({
        ...payloadA,
        view_mode: "diff",
      });
      await new Promise((resolve) => setTimeout(resolve, 20));
    });
    assert.ok(container.querySelector("[data-testid='gota-diff-placeholder']"));
    assert.equal(
      (container.querySelector(".gota-editor-host") as unknown as HTMLElement).dataset.viewMode,
      "diff",
    );
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});

test("host hot refresh passes preserveSelection/addToHistory/emitUpdate replace options", () => {
  const localDoc = createSpikeSampleDocument("d".repeat(64));
  const remoteDoc = {
    ...localDoc,
    content: [
      {
        type: "paragraph" as const,
        id: "p-remote",
        content: [{ type: "text" as const, text: "Remote hot refresh" }],
      },
    ],
  };
  const replaced: Array<{ next: unknown; options: unknown }> = [];
  let scrollSet = 0;
  const editor: EditorHandleLike = {
    getKdoc: () => remoteDoc,
    replaceDocument: (next, options) => {
      replaced.push({ next, options });
      return true;
    },
  };
  const controller = createEditorHostController({
    getEditor: () => editor,
    getScrollTop: () => 42,
    setScrollTop: () => {
      scrollSet += 1;
    },
  });
  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha",
      view_mode: "editor",
      scroll_top: 42,
      rev: 1,
      content_hash: "sha256:alpha",
      kdoc: localDoc as unknown as Record<string, unknown>,
    }),
    true,
  );
  const initialScrollSets = scrollSet;
  assert.equal(replaced.length, 1);
  assert.deepEqual(replaced[0].options, {
    preserveSelection: false,
    addToHistory: false,
    emitUpdate: false,
  });

  // Hot refresh: preserve selection/scroll, no history entry, no update event loop.
  assert.equal(
    controller.applyHostDocument({
      has_document: true,
      tab_id: "tab-a",
      doc_id: "doc-a",
      title: "Alpha",
      view_mode: "editor",
      scroll_top: 0,
      rev: 2,
      content_hash: "sha256:beta",
      kdoc: remoteDoc as unknown as Record<string, unknown>,
      replace: {
        preserveSelection: true,
        addToHistory: false,
        emitUpdate: false,
      },
    }),
    true,
  );
  assert.equal(replaced.length, 2);
  assert.deepEqual(replaced[1].options, {
    preserveSelection: true,
    addToHistory: false,
    emitUpdate: false,
  });
  assert.equal(scrollSet, initialScrollSets, "hot refresh should not reset scroll");
  assert.equal(controller.probe().dirty, false, "hot refresh must not mark dirty");
  assert.equal(controller.probe().rev, 2);
});

test("resource adapter resolves read-only drawing snapshots over mygo://drawing", async () => {
  assert.equal(isValidDrawingId("drw_1"), true);
  assert.equal(isValidDrawingId("../bad"), false);
  const adapter = createGotaResourceAdapter({
    getDrawingPreview: async (drawingId, version) => {
      if (drawingId === "drw_1" && version === 2) {
        return { src: "mygo://drawing/drw_1/2", title: "Arch Board" };
      }
      return null;
    },
  });
  const resolved = await adapter.resolveDrawing!("drw_1", 2);
  assert.equal(resolved?.src, "mygo://drawing/drw_1/2");
  assert.equal(resolved?.title, "Arch Board");
  assert.equal(await adapter.resolveDrawing!("drw_1", 9), null);
  assert.equal(await adapter.resolveDrawing!("../bad", 2), null);
  assert.equal(await adapter.resolveDrawing!("drw_1", 0), null);

  // Unsafe or non-mygo sources are rejected rather than rendered.
  const unsafeAdapter = createGotaResourceAdapter({
    getDrawingPreview: async () => ({ src: "https://evil.example/a.svg" }),
  });
  assert.equal(await unsafeAdapter.resolveDrawing!("drw_1", 2), null);
  const throwingAdapter = createGotaResourceAdapter({
    getDrawingPreview: async () => {
      throw new Error("bridge down");
    },
  });
  assert.equal(await throwingAdapter.resolveDrawing!("drw_1", 2), null);

  const calls: Array<{ method: string; args: unknown[] }> = [];
  const call = async <T = unknown>(method: string, ...args: unknown[]): Promise<T> => {
    calls.push({ method, args });
    return {
      available: true,
      src: "mygo://drawing/drw_9/3",
      title: "Bridge Board",
      width_px: 320,
      height_px: 200,
    } as T;
  };
  const bridgePreview = await fetchDrawingPreviewViaBridge(call, "drw_9", 3);
  assert.equal(bridgePreview?.src, "mygo://drawing/drw_9/3");
  assert.equal(bridgePreview?.widthPx, 320);
  assert.equal(calls[0].method, "HostBridge.GetDrawingPreview");
  assert.deepEqual(calls[0].args, ["drw_9", 3]);
  const invalidBridge = await fetchDrawingPreviewViaBridge(
    async () => ({ available: true, src: "javascript:alert(1)" }) as never,
    "drw_9",
    3,
  );
  assert.equal(invalidBridge, null);
});

test("App renders imported drawingBlock snapshot preview and unavailable placeholder", async () => {
  const validSha = "c".repeat(64);
  const drawingDoc = (drawingId: string, title: string) => ({
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      {
        type: "paragraph",
        id: "p_draw",
        content: [{ type: "text", text: "Imported drawing" }],
      },
      {
        type: "drawingBlock",
        id: "blk_draw",
        attrs: { drawingId, version: 1, title, width: 320, align: "center" },
      },
    ],
  });
  const payload = {
    has_document: true,
    tab_id: "tab-draw",
    doc_id: "doc-draw",
    title: "Drawing Doc",
    view_mode: "editor" as const,
    scroll_top: 0,
    rev: 1,
    content_hash: "sha256:draw",
    kdoc: drawingDoc("drw_1", "Arch Board"),
  };
  const bridgeCalls: Array<{ method: string; args: unknown[] }> = [];
  const previousMygo = (win as unknown as { mygo?: unknown }).mygo;
  (win as unknown as { mygo: unknown }).mygo = {
    call: async (method: string, ...args: unknown[]) => {
      bridgeCalls.push({ method, args });
      if (method === "HostBridge.GetActiveDocument") return payload;
      if (method === "HostBridge.GetDrawingPreview") {
        const [drawingId, version] = args as [string, number];
        if (drawingId === "drw_1" && version === 1) {
          return {
            available: true,
            src: "mygo://drawing/drw_1/1",
            title: "Arch Board",
            width_px: 320,
            height_px: 200,
          };
        }
        return { available: false };
      }
      if (method === "HostBridge.SampleAssetSHA256") return validSha;
      if (method === "HostBridge.OnWindowBlur") return {};
      if (method === "HostBridge.UpdateTabScroll") return null;
      if (method === "HostBridge.NotifyEditorDirty") return null;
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
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 120));
    });
    const figure = container.querySelector("figure[data-node='drawingBlock']");
    assert.ok(figure, "expected imported drawingBlock figure");
    const img = figure.querySelector("img.kdoc-drawing-img") as HTMLImageElement | null;
    assert.ok(img, `expected drawing snapshot img, state=${figure.getAttribute("data-drawing-state")}`);
    assert.equal(img.getAttribute("src"), "mygo://drawing/drw_1/1");
    assert.equal(figure.getAttribute("data-drawing-id"), "drw_1");
    assert.ok(
      bridgeCalls.some(
        (c) =>
          c.method === "HostBridge.GetDrawingPreview" &&
          c.args[0] === "drw_1" &&
          c.args[1] === 1,
      ),
      "expected HostBridge.GetDrawingPreview bridge call",
    );

    // Missing snapshot renders the static unavailable placeholder rather than an <img>.
    await act(async () => {
      const hostApi = (win as unknown as { __gotaHost: { applyHostDocument: (p: unknown) => boolean } }).__gotaHost;
      hostApi.applyHostDocument({
        ...payload,
        kdoc: drawingDoc("drw_missing", "Missing Board"),
      });
      await new Promise((resolve) => setTimeout(resolve, 120));
    });
    const missingFigure = container.querySelector("figure[data-node='drawingBlock']");
    assert.ok(missingFigure);
    assert.equal(missingFigure.getAttribute("data-drawing-state"), "error");
    assert.equal(missingFigure.querySelector("img.kdoc-drawing-img"), null);
    assert.ok(
      (missingFigure.textContent ?? "").includes("画板内容不可用"),
      `expected drawing unavailable placeholder, got ${missingFigure.textContent}`,
    );
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    (win as unknown as { mygo?: unknown }).mygo = previousMygo;
  }
});
