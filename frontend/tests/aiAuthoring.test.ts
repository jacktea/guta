import assert from "node:assert/strict";
import test from "node:test";
import {
  appendBlocksWithUniqueIds,
  createAiAuthoringBridge,
  extractDocumentTextForAi,
  hasSpecialRefBlocks,
  normalizeDocumentAiAction,
} from "../src/aiAuthoring.ts";

test("normalizeDocumentAiAction falls back to rewrite for unknown actions", () => {
  assert.equal(normalizeDocumentAiAction("polish"), "polish");
  assert.equal(normalizeDocumentAiAction("structurize"), "structurize");
  assert.equal(normalizeDocumentAiAction("bogus"), "rewrite");
  assert.equal(normalizeDocumentAiAction(undefined), "rewrite");
});

test("extractDocumentTextForAi formats headings, lists, quotes and code blocks", () => {
  const kdoc = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      { type: "heading", id: "h1", attrs: { level: 2 }, content: [{ type: "text", text: "概览" }] },
      { type: "paragraph", id: "p1", content: [{ type: "text", text: "正文内容" }] },
      {
        type: "bulletList",
        id: "ul1",
        content: [
          { type: "listItem", id: "li1", content: [{ type: "paragraph", id: "lp1", content: [{ type: "text", text: "条目一" }] }] },
        ],
      },
      { type: "codeBlock", id: "cb1", attrs: { language: "go" }, content: [{ type: "text", text: "fmt.Println(1)" }] },
    ],
  };
  const out = extractDocumentTextForAi(kdoc);
  assert.match(out, /## 概览/);
  assert.match(out, /正文内容/);
  assert.match(out, /- 条目一/);
  assert.match(out, /```go\nfmt\.Println\(1\)\n```/);
});

test("hasSpecialRefBlocks detects image, attachment and drawingBlock nodes recursively", () => {
  assert.equal(hasSpecialRefBlocks({ type: "document", content: [{ type: "paragraph", content: [] }] }), false);
  assert.equal(
    hasSpecialRefBlocks({
      type: "document",
      content: [{ type: "callout", content: [{ type: "image", attrs: { assetId: "abc" } }] }],
    }),
    true,
  );
  assert.equal(
    hasSpecialRefBlocks({
      type: "document",
      content: [{ type: "drawingBlock", attrs: { drawingId: "d1", version: 1 } }],
    }),
    true,
  );
});

test("appendBlocksWithUniqueIds preserves existing IDs and deduplicates new blocks", () => {
  const current = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [{ type: "paragraph", id: "p1", content: [{ type: "text", text: "old" }] }],
  };
  const preview = {
    schema: "kdoc",
    version: 1,
    type: "document",
    content: [
      { type: "paragraph", id: "p1", content: [{ type: "text", text: "new1" }] },
      { type: "paragraph", id: "p2", content: [{ type: "text", text: "new2" }] },
    ],
  };
  const merged = appendBlocksWithUniqueIds(current, preview);
  const content = merged.content as Array<{ id: string }>;
  assert.equal(content.length, 3);
  assert.equal(content[0].id, "p1");
  assert.notEqual(content[1].id, "p1");
  assert.equal(content[2].id, "p2");
});

test("createAiAuthoringBridge dispatches streaming events and cancels on abort", async () => {
  const calls: Array<{ method: string; args: unknown[] }> = [];
  let opened: string | null = null;
  let capturedStreamId = "";
  let resolveStart: ((v: unknown) => void) | undefined;

  const { assistant, api } = createAiAuthoringBridge({
    getActiveDocId: () => "doc_123",
    onOpenDocumentAi: (act) => {
      opened = act;
    },
    getBridge: () => ({
      call: <T = unknown>(method: string, ...args: unknown[]): Promise<T> => {
        calls.push({ method, args });
        if (method === "HostBridge.StartAiAuthoring") {
          const req = args[0] as { stream_id: string };
          capturedStreamId = req.stream_id;
          return new Promise<T>((resolve) => {
            resolveStart = resolve as (v: unknown) => void;
          });
        }
        return Promise.resolve(null as T);
      },
    }),
  });

  assert.equal(api.openDocumentAi("expand"), true);
  assert.equal(opened, "expand");

  const deltas: string[] = [];
  let doneCount = 0;
  let previewCount = 0;
  const ac = new AbortController();

  const streamPromise = assistant.stream(
    { action: "polish", scope: "selection", selectedText: "hi" },
    {
      onDelta: (t) => deltas.push(t),
      onKdocPreview: () => {
        previewCount += 1;
      },
      onDone: () => {
        doneCount += 1;
      },
      onError: (err) => {
        assert.fail(`unexpected error: ${err.message}`);
      },
    },
    ac.signal,
  );

  // Wait one microtask so StartAiAuthoring is registered.
  await Promise.resolve();
  assert.ok(capturedStreamId);

  api.dispatch({ stream_id: capturedStreamId, type: "delta", delta: "hello " });
  api.dispatch({ stream_id: capturedStreamId, type: "delta", delta: "world" });
  api.dispatch({
    stream_id: capturedStreamId,
    type: "kdocPreview",
    kdoc_preview: { schema: "kdoc", version: 1, type: "document", content: [] },
  });
  api.dispatch({ stream_id: capturedStreamId, type: "done", finish_reason: "stop" });

  // Resolving with the same preview/done must NOT double-fire callbacks.
  resolveStart?.({
    stream_id: capturedStreamId,
    kdoc_preview: { schema: "kdoc", version: 1, type: "document", content: [] },
    finish_reason: "stop",
  });
  await streamPromise;

  assert.deepEqual(deltas, ["hello ", "world"]);
  assert.equal(previewCount, 1);
  assert.equal(doneCount, 1);

  // Verify abort sends CancelAiAuthoring with matching stream_id.
  const ac2 = new AbortController();
  const p2 = assistant.stream(
    { action: "draft", scope: "selection", instruction: "write" },
    {
      onDelta: () => {},
      onKdocPreview: () => {},
      onDone: () => {},
      onError: () => {},
    },
    ac2.signal,
  );
  await Promise.resolve();
  const secondStreamId = capturedStreamId;
  ac2.abort();
  resolveStart?.({ stream_id: secondStreamId, aborted: true });
  await p2;

  assert.ok(
    calls.some(
      (c) => c.method === "HostBridge.CancelAiAuthoring" && c.args[0] === secondStreamId,
    ),
  );
});
