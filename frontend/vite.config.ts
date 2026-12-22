import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  base: "./",
  optimizeDeps: {
    // @drawing-board/designer ships prebuilt ESM with DedicatedWorker URLs
    // resolved via import.meta.url; prebundling would break those URLs.
    exclude: ["@drawing-board/designer"],
  },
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
