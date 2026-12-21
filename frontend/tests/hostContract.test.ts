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
  createGotaResourceAdapter,
  createSpikeSampleDocument,
} from "../src/editorConfig.ts";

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
