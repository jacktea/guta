import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { DEDUPE_PACKAGES, resolveLocalKdocConfig } from "./vite.kdocLocal.ts";

// pdf-viewer-core 1.0+ no longer statically self-references pdf_tools_bg.wasm /
// pdf-tools-worker.js (tools assets are host-injected via tools config), so the
// read-only static site build emits no PDF tools assets on its own. The
// copy-pdfjs-assets script also skips wasm/worker for this site target.

const frontendRoot = fileURLToPath(new URL(".", import.meta.url));
const localKdoc = resolveLocalKdocConfig(process.env.KDOC_LOCAL_DIR);

export default defineConfig({
  root: fileURLToPath(new URL("./site", import.meta.url)),
  plugins: [react()],
  base: "./",
  resolve: {
    alias: localKdoc.aliases,
    dedupe: DEDUPE_PACKAGES,
  },
  ...(localKdoc.exclude.length > 0
    ? { optimizeDeps: { exclude: localKdoc.exclude } }
    : {}),
  ...(localKdoc.allow.length > 0
    ? { server: { fs: { allow: [frontendRoot, ...localKdoc.allow] } } }
    : {}),
  build: {
    outDir: fileURLToPath(new URL("./dist-site", import.meta.url)),
    emptyOutDir: true,
    assetsDir: "app",
    assetsInlineLimit: 0,
  },
});
