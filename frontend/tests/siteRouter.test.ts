import test from "node:test";
import assert from "node:assert/strict";
import {
  buildDocRoute,
  buildFolderRoute,
  buildHomeRoute,
  buildTagRoute,
  parseHashRoute,
} from "../site/router.ts";

// Mirrors SAME_ORIGIN_ROUTE inside @docfabric/kdoc-editor-bundle/dist/kdoc-renderer/render.js.
const SAME_ORIGIN_ROUTE = /^(?:\/(?!\/)|#\/)[^\\\s<>"]*$/;

test("parseHashRoute handles home, doc, doc+block, folder, and encoded tag routes", () => {
  assert.deepEqual(parseHashRoute(""), { kind: "home" });
  assert.deepEqual(parseHashRoute("#"), { kind: "home" });
  assert.deepEqual(parseHashRoute("#/"), { kind: "home" });
  assert.deepEqual(parseHashRoute("#/unknown/path"), { kind: "home" });

  assert.deepEqual(parseHashRoute("#/doc/node-123"), {
    kind: "doc",
    nodeId: "node-123",
  });
  assert.deepEqual(parseHashRoute("#/doc/node-123/sec_2"), {
    kind: "doc",
    nodeId: "node-123",
    blockId: "sec_2",
  });
  assert.deepEqual(parseHashRoute("#/doc/my%20doc/blk%2F1"), {
    kind: "doc",
    nodeId: "my doc",
    blockId: "blk/1",
  });
  assert.deepEqual(parseHashRoute("#/folder/folder-9"), {
    kind: "folder",
    nodeId: "folder-9",
  });
  assert.deepEqual(parseHashRoute("#/tag/%E6%9E%B6%E6%9E%84%E8%AE%BE%E8%AE%A1"), {
    kind: "tag",
    tag: "架构设计",
  });
  // Empty identifier segments safely fall back to home.
  assert.deepEqual(parseHashRoute("#/doc/"), { kind: "home" });
  assert.deepEqual(parseHashRoute("#/folder/"), { kind: "home" });
  assert.deepEqual(parseHashRoute("#/tag/"), { kind: "home" });
  // Malformed percent encoding does not throw.
  assert.deepEqual(parseHashRoute("#/tag/%E0%A4%A"), {
    kind: "tag",
    tag: "%E0%A4%A",
  });
});

test("route builders emit encoded hash routes compatible with kdoc SAME_ORIGIN_ROUTE", () => {
  assert.equal(buildHomeRoute(), "#/");
  const docRoute = buildDocRoute("node-42");
  const blockRoute = buildDocRoute("node 42", "sec_3");
  const folderRoute = buildFolderRoute("dir/1");
  const tagRoute = buildTagRoute("架构/规范");

  assert.equal(docRoute, "#/doc/node-42");
  assert.equal(blockRoute, "#/doc/node%2042/sec_3");
  assert.equal(folderRoute, "#/folder/dir%2F1");
  assert.equal(tagRoute, "#/tag/%E6%9E%B6%E6%9E%84%2F%E8%A7%84%E8%8C%83");

  for (const href of [buildHomeRoute(), docRoute, blockRoute, folderRoute, tagRoute]) {
    assert.match(href, SAME_ORIGIN_ROUTE);
  }
});
