import type { DocumentPlugin } from "./types.ts";
import { createPlaceholderPlugin } from "./placeholderPlugin.ts";

export const markdownPlugin: DocumentPlugin = createPlaceholderPlugin({
  id: "markdown",
  match: (node) => (node.doc_type ?? "").toLowerCase() === "markdown",
  label: "Markdown",
  description: "原生 Markdown 文档插件（按需加载）",
  editable: false,
});
