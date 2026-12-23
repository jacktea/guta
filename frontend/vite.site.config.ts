import { fileURLToPath } from "node:url";
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";

/**
 * Strips Vite-resolvable URL references to pdf_tools_bg.wasm and
 * pdf-tools-worker.js inside @jacktea/pdf-viewer-core so the slim read-only
 * static site never emits or bundles those export/edit-only assets.
 */
function stripPdfToolsAssetsPlugin(): Plugin {
  return {
    name: "gota-strip-pdf-tools-assets",
    transform(code, id) {
      if (!id.includes("@jacktea/pdf-viewer-core")) return null;
      if (!code.includes("pdf_tools_bg.wasm") && !code.includes("pdf-tools-worker.js")) {
        return null;
      }
      const next = code
        .replace(/new URL\((["'])(?:\.\/)?pdf_tools_bg\.wasm\1,\s*import\.meta\.url\)/g, 'new URL("about:blank")')
        .replace(/new Worker\(new URL\((["'])(?:\.\/)?pdf-tools-worker\.js\1,\s*import\.meta\.url\),\s*\{[^}]*\}\)/g, '(() => { throw new Error("PDF tools disabled in read-only static site"); })()');
      return { code: next, map: null };
    },
  };
}

export default defineConfig({
  root: fileURLToPath(new URL("./site", import.meta.url)),
  plugins: [stripPdfToolsAssetsPlugin(), react()],
  base: "./",
  build: {
    outDir: fileURLToPath(new URL("./dist-site", import.meta.url)),
    emptyOutDir: true,
    assetsDir: "app",
    assetsInlineLimit: 0,
  },
});
