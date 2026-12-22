import type { DocumentPlugin } from "./types.ts";
import { createPlaceholderPlugin } from "./placeholderPlugin.ts";

export const drawingPlugin: DocumentPlugin = createPlaceholderPlugin({
  id: "drawing",
  match: (node) => (node.doc_type ?? "").toLowerCase() === "drawing",
  label: "Drawing",
  description: "Drawing 画板文档插件（按需加载）",
  editable: false,
});
