import test from "node:test";
import assert from "node:assert/strict";
import { applySiteTheme, resolveSiteTheme } from "../site/theme.ts";
import { buildReadOnlyPdfViewerConfig } from "../site/pdfConfig.ts";
import { pdfJsResources } from "../src/plugins/pdfResources.ts";
import { DEFAULT_DARK_THEME, DEFAULT_LIGHT_THEME } from "../src/theme.ts";

function makeFakeElement() {
  const attrs = new Map<string, string>();
  const props = new Map<string, string>();
  return {
    attrs,
    props,
    style: {
      colorScheme: "",
      setProperty(k: string, v: string) {
        props.set(k, v);
      },
    },
    setAttribute(k: string, v: string) {
      attrs.set(k, v);
    },
  };
}

test("resolveSiteTheme and applySiteTheme apply light/dark theme pairs from site.json", () => {
  const pair = {
    mode: "system",
    light: { ...DEFAULT_LIGHT_THEME, id: "sepia-paper", name: "Sepia" },
    dark: { ...DEFAULT_DARK_THEME, id: "nord-dark", name: "Nord" },
  };

  assert.equal(resolveSiteTheme(pair, "system", false).id, "sepia-paper");
  assert.equal(resolveSiteTheme(pair, "system", true).id, "nord-dark");
  assert.equal(resolveSiteTheme(pair, "light", true).id, "sepia-paper");
  assert.equal(resolveSiteTheme(pair, "dark", false).id, "nord-dark");

  const docEl = makeFakeElement();
  const resolved = resolveSiteTheme(pair, "dark", false);
  applySiteTheme(resolved, docEl as unknown as HTMLElement);
  assert.equal(docEl.attrs.get("data-guta-theme-id"), "nord-dark");
  assert.equal(docEl.attrs.get("data-guta-theme-mode"), "dark");
  assert.equal(docEl.attrs.get("data-mode"), "dark");
  assert.equal(docEl.props.get("--guta-bg"), DEFAULT_DARK_THEME.tokens.background);
});

test("buildReadOnlyPdfViewerConfig enforces strict read-only preview mode and local ./pdfjs/ resources", () => {
  const cfg = buildReadOnlyPdfViewerConfig("dark", "en");
  assert.equal(cfg.persistence, "none");
  assert.equal(cfg.theme, "dark");
  assert.equal(cfg.locale, "en-US");

  const permissions = cfg.permissions as Record<string, unknown>;
  assert.equal(permissions.documentMode, "preview");

  const annotations = cfg.annotations as Record<string, unknown>;
  assert.equal(annotations.editable, false);
  assert.equal(annotations.deletable, false);
  assert.equal(annotations.autoSave, false);

  const features = cfg.features as Record<string, unknown>;
  assert.equal(features.pageEditing, false);
  assert.equal(features.watermarks, false);
  assert.equal(features.dragAndDrop, false);

  const layoutMode = cfg.layoutMode as Record<string, unknown>;
  assert.equal(layoutMode.layout, "full");
  const layout = cfg.layout as Record<string, unknown>;
  assert.equal(layout.rightPanelVisible, false);

  const cfgWithAnnotations = buildReadOnlyPdfViewerConfig("light", "zh", { hasAnnotations: true });
  const layoutWithAnnotations = cfgWithAnnotations.layout as Record<string, unknown>;
  assert.equal(layoutWithAnnotations.rightPanelVisible, true);
  const header = layoutMode.header as Record<string, unknown>;
  assert.equal(header.visible, false);
  assert.deepEqual(header.modes, ["preview"]);
  assert.deepEqual(header.buttons, []);
  const modes = layoutMode.modes as Record<string, Record<string, unknown>>;
  const previewFeatures = modes.preview.features as Record<string, unknown>;
  assert.equal(previewFeatures.annotation, false);
  assert.equal(previewFeatures.pageEditing, false);
  const previewToolbar = modes.preview.toolbar as Array<{ key?: string }>;
  assert.equal(previewToolbar.some((item) => item.key === "openLocal" || item.key === "openRemote"), false);

  const resources = pdfJsResources("./pdfjs/");
  assert.equal(resources.workerSrc, "./pdfjs/pdf.worker.min.mjs");
  assert.equal(resources.cMapUrl, "./pdfjs/cmaps/");
  assert.equal(resources.standardFontDataUrl, "./pdfjs/standard_fonts/");
  assert.equal(resources.cMapPacked, true);
});
