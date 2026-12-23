#!/usr/bin/env node
/**
 * Copies the vendored PDF.js offline assets (worker, CMaps, standard fonts)
 * from the installed @jacktea/pdf-viewer-component dist into frontend/dist/pdfjs
 * so the mygo:// protocol serves them fully offline.
 *
 * Also copies the on-demand PDF tools worker/WASM next to the Vite chunk so the
 * explicit "export annotated PDF" action can lazy-load them without touching
 * normal reading/annotation flows.
 */
import { cpSync, existsSync, mkdirSync, readdirSync, rmSync, statSync } from "node:fs";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const isSiteTarget = process.argv.includes("--site");
const scriptDir = dirname(fileURLToPath(import.meta.url));
const frontendDir = resolve(scriptDir, "..");
const distDir = join(frontendDir, isSiteTarget ? "dist-site" : "dist");
const pdfjsDir = join(distDir, "pdfjs");

const copyFilter = isSiteTarget
  ? (src) => {
      const name = basename(src);
      return !name.startsWith("._") && name !== ".DS_Store";
    }
  : undefined;

function mustCopy(src, dest, label) {
  if (!existsSync(src)) {
    console.error(`[copy-pdfjs-assets] FAIL: missing ${label}: ${src}`);
    process.exit(1);
  }
  cpSync(src, dest, { recursive: true, ...(copyFilter ? { filter: copyFilter } : {}) });
  return src;
}

const componentDist = join(frontendDir, "node_modules", "@jacktea", "pdf-viewer-component", "dist");
const coreDist = join(frontendDir, "node_modules", "@jacktea", "pdf-viewer-core", "dist");

if (!existsSync(distDir)) {
  console.error(`[copy-pdfjs-assets] FAIL: ${distDir} missing; run vite build first`);
  process.exit(1);
}
if (isSiteTarget) {
  rmSync(pdfjsDir, { recursive: true, force: true });
}
mkdirSync(pdfjsDir, { recursive: true });

mustCopy(
  join(componentDist, "pdf.worker.min.mjs"),
  join(pdfjsDir, "pdf.worker.min.mjs"),
  "pdf.worker.min.mjs",
);
mustCopy(join(componentDist, "cmaps"), join(pdfjsDir, "cmaps"), "cmaps");
mustCopy(
  join(componentDist, "standard_fonts"),
  join(pdfjsDir, "standard_fonts"),
  "standard_fonts",
);

// Required offline Chinese CMap + standard font sentinels.
for (const required of [
  join(pdfjsDir, "pdf.worker.min.mjs"),
  join(pdfjsDir, "cmaps", "Adobe-GB1-UCS2.bcmap"),
  join(pdfjsDir, "standard_fonts", "LiberationSans-Regular.ttf"),
]) {
  if (!existsSync(required) || statSync(required).size === 0) {
    console.error(`[copy-pdfjs-assets] FAIL: missing/empty ${required}`);
    process.exit(1);
  }
}

if (isSiteTarget) {
  // Static site read-only PDF.js bundle must exclude pdf-tools-worker.js and pdf_tools_bg.wasm.
  for (const excluded of ["pdf-tools-worker.js", "pdf_tools_bg.wasm"]) {
    rmSync(join(pdfjsDir, excluded), { force: true });
  }
} else {
  // On-demand PDF tools worker + WASM for explicit annotated PDF export (desktop only).
  for (const file of ["pdf-tools-worker.js", "pdf_tools_bg.wasm"]) {
    const src = join(coreDist, file);
    if (!existsSync(src)) continue;
    mustCopy(src, join(pdfjsDir, file), file);
    mkdirSync(join(distDir, "assets"), { recursive: true });
    mustCopy(src, join(distDir, "assets", file), file);
  }
}

const cmapCount = readdirSync(join(pdfjsDir, "cmaps")).length;
const fontCount = readdirSync(join(pdfjsDir, "standard_fonts")).length;
const outLabel = isSiteTarget ? "frontend/dist-site/pdfjs" : "frontend/dist/pdfjs";
console.log(
  `[copy-pdfjs-assets] copied worker + ${cmapCount} CMaps + ${fontCount} standard fonts into ${outLabel}`,
);
