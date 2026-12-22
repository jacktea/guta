import type { DocumentPlugin } from "./types.ts";
import { createPlaceholderPlugin } from "./placeholderPlugin.ts";

export const filePlugin: DocumentPlugin = createPlaceholderPlugin({
  id: "file",
  match: (node) => {
    const docType = (node.doc_type ?? "").toLowerCase();
    return docType === "file" || docType === "";
  },
  label: "File",
  description: "通用文件文档插件（按需加载）",
  editable: false,
});
