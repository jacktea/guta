import test from "node:test";
import assert from "node:assert/strict";
import { activeTocIdByScroll, extractDocumentTocFromJson } from "../site/toc.ts";

test("extractDocumentTocFromJson extracts headings with numbering, skips codeBlocks, and deduplicates IDs", () => {
  const doc = {
    type: "document",
    content: [
      {
        type: "heading",
        id: "h-intro",
        attrs: { level: 1, numbering: true },
        content: [{ type: "text", text: "Overview" }],
      },
      {
        type: "codeBlock",
        content: [
          {
            type: "heading",
            attrs: { level: 2 },
            content: [{ type: "text", text: "Not a heading" }],
          },
        ],
      },
      {
        type: "heading",
        id: "h-sub",
        attrs: { level: 2, numbering: true },
        content: [{ type: "text", text: "Details" }],
      },
      {
        type: "heading",
        id: "h-sub",
        attrs: { level: 3 },
        content: [{ type: "text", text: "More Details" }],
      },
    ],
  };

  const items = extractDocumentTocFromJson(doc);
  assert.equal(items.length, 3);
  assert.deepEqual(
    items.map((item) => ({
      id: item.id,
      blockId: item.blockId,
      level: item.level,
      depth: item.depth,
      text: item.text,
      number: item.number,
    })),
    [
      { id: "h-intro", blockId: "h-intro", level: 1, depth: 0, text: "Overview", number: "1" },
      { id: "h-sub", blockId: "h-sub", level: 2, depth: 1, text: "Details", number: "1.1" },
      { id: "h-sub#1", blockId: "h-sub", level: 3, depth: 2, text: "More Details", number: undefined },
    ],
  );
});

test("activeTocIdByScroll tracks active heading as viewport scrolls", () => {
  const entries = [
    { id: "h1", top: 20 },
    { id: "h2", top: 220 },
    { id: "h3", top: 640 },
  ];
  assert.equal(activeTocIdByScroll([], 0), null);
  assert.equal(activeTocIdByScroll(entries, 0, 84), "h1");
  assert.equal(activeTocIdByScroll(entries, 180, 84), "h2");
  assert.equal(activeTocIdByScroll(entries, 600, 84), "h3");
});
