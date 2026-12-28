import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { DEDUPE_PACKAGES, resolveLocalKdocConfig } from "./vite.kdocLocal.ts";

const frontendRoot = fileURLToPath(new URL(".", import.meta.url));
const localKdoc = resolveLocalKdocConfig(process.env.KDOC_LOCAL_DIR);

export default defineConfig({
  plugins: [react()],
  base: "./",
  resolve: {
    alias: localKdoc.aliases,
    dedupe: DEDUPE_PACKAGES,
  },
  optimizeDeps: {
    // @drawing-board/designer ships prebuilt ESM with DedicatedWorker URLs
    // resolved via import.meta.url; prebundling would break those URLs.
    exclude: ["@drawing-board/designer", ...localKdoc.exclude],
  },
  ...(localKdoc.allow.length > 0
    ? { server: { fs: { allow: [frontendRoot, ...localKdoc.allow] } } }
    : {}),
  build: {
    outDir: "dist",
    emptyOutDir: true,
    assetsInlineLimit: 0,
    rollupOptions: {
      input: {
        main: fileURLToPath(new URL("./index.html", import.meta.url)),
        drawingBoardSpike: fileURLToPath(
          new URL("./drawing-board-spike.html", import.meta.url),
        ),
      },
    },
  },
});
