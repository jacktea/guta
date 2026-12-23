import test from "node:test";
import assert from "node:assert/strict";
import {
  buildHighlightSegments,
  createSearchClient,
  searchEntries,
} from "../site/search.ts";
import type { SearchEntry, SearchIndex } from "../site/types.ts";

const sampleEntries: SearchEntry[] = [
  {
    id: "doc-body",
    title: "Daily Note",
    path: "Notes",
    tags: ["journal"],
    doc_type: "markdown",
    excerpt: "Morning standup",
    body: "Deep dive into architecture patterns and search ranking.",
  },
  {
    id: "doc-title",
    title: "Architecture Guide",
    path: "Docs",
    tags: ["spec"],
    doc_type: "kdoc",
    excerpt: "Overview of modules",
    body: "General design principles.",
  },
  {
    id: "doc-zh",
    title: "静态站点发布指南",
    path: "手册 / 发布",
    tags: ["静态站", "发布"],
    doc_type: "kdoc",
    excerpt: "支持中文子串检索与英文前缀匹配。",
    body: "包含目录树、双链与离线搜索功能。",
  },
  {
    id: "doc-tag",
    title: "Deployment Notes",
    path: "Ops",
    tags: ["architecture", "pages"],
    doc_type: "markdown",
    excerpt: "CI checklist",
    body: "Build steps.",
  },
];

test("searchEntries ranks title > tags > path > excerpt > body and supports zh substring + en prefix", () => {
  const results = searchEntries(sampleEntries, "arch");
  assert.deepEqual(
    results.map((r) => r.entry.id),
    ["doc-title", "doc-tag", "doc-body"],
  );
  assert.ok(results[0].score > results[1].score);
  assert.ok(results[1].score > results[2].score);

  const zhResults = searchEntries(sampleEntries, "子串检索");
  assert.equal(zhResults.length, 1);
  assert.equal(zhResults[0].entry.id, "doc-zh");
  assert.ok(zhResults[0].snippet.includes("子串检索"));

  assert.deepEqual(searchEntries(sampleEntries, "   "), []);
});

test("buildHighlightSegments returns safe matched/unmatched segments without HTML", () => {
  const segments = buildHighlightSegments(
    "Hello <script> Architecture Guide",
    "arch",
  );
  assert.deepEqual(segments, [
    { text: "Hello <script> ", match: false },
    { text: "Arch", match: true },
    { text: "itecture Guide", match: false },
  ]);

  const zhSegments = buildHighlightSegments("静态站点发布指南", "站点发布");
  assert.deepEqual(zhSegments, [
    { text: "静态", match: false },
    { text: "站点发布", match: true },
    { text: "指南", match: false },
  ]);
});

test("createSearchClient lazy-loads ./data/search.json only once on first query", async () => {
  let fetchCalls = 0;
  const mockIndex: SearchIndex = {
    schema_version: 1,
    generated_at: "2026-12-23T00:00:00Z",
    entries: sampleEntries,
  };

  const client = createSearchClient(async (url) => {
    fetchCalls += 1;
    assert.equal(url, "./data/search.json");
    return new Response(JSON.stringify(mockIndex), {
      status: 200,
      headers: { "content-type": "application/json" },
    });
  });

  // Constructing the client must not fetch anything.
  assert.equal(fetchCalls, 0);

  const first = await client.search("静态站点");
  assert.equal(fetchCalls, 1);
  assert.equal(first.length, 1);
  assert.equal(first[0].entry.id, "doc-zh");

  // Second query reuses cached index.
  const second = await client.search("arch");
  assert.equal(fetchCalls, 1);
  assert.equal(second.length, 3);
});
