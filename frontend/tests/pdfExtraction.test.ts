import { test } from "node:test";
import assert from "node:assert/strict";
import {
  extractPdfPagesWithModule,
  type HeadlessViewerLike,
  type PdfExtractionModuleLike,
} from "../src/pdfExtraction.ts";
import { pdfJsResources } from "../src/plugins/pdfResources.ts";

test("pdf extraction helper uses headless viewer, offline resources and releases memory", async () => {
  const resources = pdfJsResources();
  const resourceCalls: unknown[] = [];
  const createOptions: Record<string, unknown>[] = [];
  const loadedSources: string[] = [];
  let unloadCalls = 0;
  let destroyCalls = 0;
  const viewer: HeadlessViewerLike = {
    async loadDocument(source: string) {
      loadedSources.push(source);
    },
    async getDocumentModel() {
      return {
        pages: [
          { pageIndex: 0, text: "中文测试第一页" },
          { pageIndex: 1, text: "   " },
        ],
        text: "中文测试第一页\n   ",
      };
    },
    unloadDocument() {
      unloadCalls += 1;
    },
    destroy() {
      destroyCalls += 1;
    },
  };
  const module: PdfExtractionModuleLike = {
    setPdfJsResources(opts) {
      resourceCalls.push(opts);
    },
    createHeadlessViewer(opts) {
      createOptions.push(opts);
      return viewer;
    },
  };
  const container = { id: "offscreen-container" };
  const result = await extractPdfPagesWithModule(
    module,
    "mygo://asset/" + "a".repeat(64),
    resources,
    () => container,
  );
  assert.equal(result.ok, true);
  assert.equal(result.pageCount, 2);
  assert.deepEqual(result.pages, [
    { page: 1, text: "中文测试第一页" },
    { page: 2, text: "   " },
  ]);
  assert.equal(result.hasTextLayer, true);
  assert.deepEqual(resourceCalls, [resources]);
  assert.equal(createOptions.length, 1);
  assert.equal(createOptions[0].container, container);
  assert.deepEqual(createOptions[0].pdfJsResources, resources);
  assert.deepEqual(loadedSources, ["mygo://asset/" + "a".repeat(64)]);
  assert.equal(unloadCalls, 1);
  assert.equal(destroyCalls, 1);
});

test("pdf extraction helper cleans up viewer after load/model failure", async () => {
  let unloadCalls = 0;
  let destroyCalls = 0;
  let unloadThrew = false;
  const viewer: HeadlessViewerLike = {
    async loadDocument() {
      throw new Error("corrupt pdf");
    },
    async getDocumentModel() {
      return undefined;
    },
    unloadDocument() {
      unloadCalls += 1;
      if (!unloadThrew) {
        unloadThrew = true;
        throw new Error("unload failed");
      }
    },
    destroy() {
      destroyCalls += 1;
    },
  };
  const module: PdfExtractionModuleLike = {
    createHeadlessViewer() {
      return viewer;
    },
  };
  const result = await extractPdfPagesWithModule(
    module,
    "mygo://asset/" + "b".repeat(64),
    pdfJsResources(),
    () => ({}),
  );
  assert.equal(result.ok, false);
  assert.match(result.error ?? "", /corrupt pdf/);
  assert.equal(result.pageCount, 0);
  assert.equal(unloadCalls, 1);
  assert.equal(destroyCalls, 1, "destroy must still run when unload throws");
});
