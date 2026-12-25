import test from "node:test";
import assert from "node:assert/strict";
import { Window } from "happy-dom";
import {
  attachCodeBlockDelegation,
  attachLightboxDelegation,
  renderSiteKdocBody,
} from "../site/kdocAdapter.ts";
import { getSiteTexts } from "../site/i18n.ts";
import type { DocPayload } from "../site/types.ts";

const docFixture: DocPayload = {
  id: "doc-1",
  kind: "document",
  doc_type: "kdoc",
  title: "Adapter Test",
  created_at: "2026-12-23T00:00:00Z",
  updated_at: "2026-12-23T00:00:00Z",
  markdown_anchors: { sec_2: "heading-2" },
  assets: {
    "img-ok": {
      object_id: "img-ok",
      url: "./assets/abc.png",
      filename: "diagram.png",
      mime_type: "image/png",
      byte_size: 2048,
    },
    "img-missing": {
      object_id: "img-missing",
      missing: true,
    },
    "att-ok": {
      object_id: "att-ok",
      url: "./assets/spec.zip",
      filename: "spec.zip",
      mime_type: "application/zip",
      byte_size: 4096,
    },
  },
  drawings: {
    "drw-1#2": {
      id: "drw-1",
      version: 2,
      title: "System Flow",
      svg_url: "./assets/drw-1.svg",
      png_url: "./assets/drw-1.png",
    },
    "drw-png#1": {
      id: "drw-png",
      version: 1,
      title: "Fallback PNG",
      png_url: "./assets/drw-png.png",
    },
    "drw-miss#1": {
      id: "drw-miss",
      version: 1,
      missing: true,
    },
  },
  body: {
    type: "document",
    content: [
      {
        type: "heading",
        id: "heading-2",
        attrs: { level: 2 },
        content: [{ type: "text", text: "Section Two" }],
      },
      {
        type: "paragraph",
        id: "p-links",
        content: [
          {
            type: "text",
            text: "Valid Doc Link",
            marks: [
              {
                type: "documentLink",
                attrs: { occurrenceId: "occ-1", documentId: "doc-2", blockId: "blk-5" },
              },
            ],
          },
          { type: "text", text: " | " },
          {
            type: "text",
            text: "Local Anchor",
            marks: [{ type: "link", attrs: { href: "#sec_2" } }],
          },
          { type: "text", text: " | " },
          {
            type: "text",
            text: "Broken Link",
            marks: [
              {
                type: "documentLink",
                attrs: { occurrenceId: "occ-2", documentId: "" },
              },
            ],
          },
        ],
      },
      {
        type: "image",
        id: "img-block-ok",
        attrs: { assetId: "img-ok", altText: "OK Diagram" },
      },
      {
        type: "image",
        id: "img-block-missing",
        attrs: { assetId: "img-missing", altText: "Missing Diagram" },
      },
      {
        type: "attachment",
        id: "att-block-ok",
        attrs: { assetId: "att-ok" },
      },
      {
        type: "drawingBlock",
        id: "drw-block-svg",
        attrs: { drawingId: "drw-1", version: 2, title: "System Flow" },
      },
      {
        type: "drawingBlock",
        id: "drw-block-png",
        attrs: { drawingId: "drw-png", version: 1 },
      },
      {
        type: "drawingBlock",
        id: "drw-block-miss",
        attrs: { drawingId: "drw-miss", version: 1 },
      },
      {
        type: "codeBlock",
        id: "code-1",
        attrs: { language: "ts" },
        content: [{ type: "text", text: "const answer = 42;" }],
      },
    ],
  },
};

test("renderSiteKdocBody resolves hash routes, sec_<n> anchors, assets, drawings, and degrades missing objects", () => {
  const html = renderSiteKdocBody(docFixture, "zh");

  assert.ok(html.includes('href="#/doc/doc-2/blk-5"'));
  assert.ok(html.includes('href="#/doc/doc-1/heading-2"'));
  assert.ok(html.includes("Broken Link"));
  assert.ok(!html.includes('data-kdoc-route="#/doc/"'));

  assert.ok(html.includes('src="./assets/abc.png"'));
  assert.ok(html.includes('href="./assets/spec.zip"'));
  assert.ok(html.includes('src="./assets/drw-1.svg"'));
  assert.ok(html.includes('src="./assets/drw-png.png"'));

  // Missing image and missing drawing degrade to neutral kdoc-missing placeholders.
  const missingMatches = html.match(/class="kdoc-missing"/g) ?? [];
  assert.equal(missingMatches.length, 2);
});

test("attachCodeBlockDelegation handles copy, wrap, and collapse and attachLightboxDelegation opens images", async () => {
  const win = new Window();
  const doc = win.document;
  const container = doc.createElement("div");
  container.innerHTML = renderSiteKdocBody(docFixture, "en");
  doc.body.appendChild(container);

  let copiedText = "";
  const detachCode = attachCodeBlockDelegation(
    container as unknown as HTMLElement,
    getSiteTexts("en"),
    async (text) => {
      copiedText = text;
    },
  );

  const figure = container.querySelector("figure.kdoc-code") as unknown as HTMLElement;
  const wrapBtn = container.querySelector("[data-wrap-code]") as unknown as HTMLButtonElement;
  const collapseBtn = container.querySelector("[data-collapse-code]") as unknown as HTMLButtonElement;
  const copyBtn = container.querySelector("[data-copy-code]") as unknown as HTMLButtonElement;

  wrapBtn.click();
  assert.equal(figure.getAttribute("data-wrap"), "true");
  assert.equal(wrapBtn.getAttribute("aria-pressed"), "true");

  collapseBtn.click();
  assert.equal(figure.getAttribute("data-collapsed"), "true");
  assert.equal(collapseBtn.getAttribute("aria-expanded"), "false");

  copyBtn.click();
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(copiedText, "const answer = 42;");

  let opened: { src: string; alt: string } | null = null;
  let openedItems: Array<{ src: string; alt: string; lightSurface?: boolean }> = [];
  let openedIndex = -1;
  const detachLightbox = attachLightboxDelegation(
    container as unknown as HTMLElement,
    (payload, items, index) => {
      opened = payload;
      openedItems = items;
      openedIndex = index;
    },
  );
  const img = container.querySelector("img.kdoc-image-img") as unknown as HTMLImageElement;
  img.click();
  assert.deepEqual(opened, { src: "./assets/abc.png", alt: "OK Diagram" });
  assert.equal(openedIndex, 0);
  assert.deepEqual(openedItems, [
    { src: "./assets/abc.png", alt: "OK Diagram" },
    { src: "./assets/drw-1.svg", alt: "System Flow", lightSurface: true },
    { src: "./assets/drw-png.png", alt: "Fallback PNG", lightSurface: true },
  ]);

  const drawingImgs = container.querySelectorAll("img.kdoc-drawing-img");
  (drawingImgs[1] as unknown as HTMLImageElement).click();
  assert.equal(openedIndex, 2);
  assert.deepEqual(opened, {
    src: "./assets/drw-png.png",
    alt: "Fallback PNG",
    lightSurface: true,
  });

  detachCode();
  detachLightbox();
  await win.happyDOM.close();
});

test("attachLightboxDelegation preserves DOM order and exact clicked index for duplicate image URLs", async () => {
  const win = new Window();
  const doc = win.document;
  const container = doc.createElement("div");
  container.innerHTML = [
    '<figure class="kdoc-image"><img class="kdoc-image-img" src="./assets/same.png" alt="First"></figure>',
    '<figure class="kdoc-image"><img class="kdoc-image-img" src="./assets/other.png" alt="Second"></figure>',
    '<figure class="kdoc-image"><img class="kdoc-image-img" src="./assets/same.png" alt="Third"></figure>',
  ].join("");
  doc.body.appendChild(container);

  let openedIndex = -1;
  let openedCount = 0;
  let openedAlt = "";
  const detach = attachLightboxDelegation(
    container as unknown as HTMLElement,
    (item, items, index) => {
      openedAlt = item.alt;
      openedCount = items.length;
      openedIndex = index;
    },
  );

  const imgs = container.querySelectorAll("img.kdoc-image-img");
  (imgs[2] as unknown as HTMLImageElement).click();
  assert.equal(openedCount, 3);
  assert.equal(openedIndex, 2);
  assert.equal(openedAlt, "Third");

  detach();
  await win.happyDOM.close();
});
