import test from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_DARK_THEME,
  DEFAULT_LIGHT_THEME,
  GOTA_CHROME_METRICS,
  applyThemeToDocument,
  applyThemeToDrawingDesigner,
  applyThemeToPdfViewer,
  buildDrawingDesignerThemeCSS,
  buildPdfViewerChromeCSS,
  resolveEffectiveTheme,
  syncPdfViewerShadowChrome,
  type ThemeDefinition,
} from "../src/theme.ts";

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

const nordTheme: ThemeDefinition = {
  id: "nord-dark",
  name: "Nord",
  mode: "dark",
  tokens: {
    background: "#2e3440",
    surface: "#272c36",
    surface_hover: "#3b4252",
    surface_pressed: "#434c5e",
    border: "#3b4252",
    text: "#eceff4",
    text_muted: "#a5b1c2",
    accent: "#88c0d0",
    accent_hover: "#8fbcbb",
    accent_pressed: "#81a1c1",
    accent_text: "#1e222a",
    tok_kw: "#81a1c1",
  },
};

test("resolveEffectiveTheme respects explicit mode and system preference", () => {
  const darkRes = resolveEffectiveTheme(
    { themeMode: "system", lightTheme: DEFAULT_LIGHT_THEME, darkTheme: nordTheme },
    true,
  );
  assert.equal(darkRes.id, "nord-dark");

  const lightRes = resolveEffectiveTheme(
    { themeMode: "system", lightTheme: DEFAULT_LIGHT_THEME, darkTheme: nordTheme },
    false,
  );
  assert.equal(lightRes.id, DEFAULT_LIGHT_THEME.id);

  const forcedDark = resolveEffectiveTheme(
    { themeMode: "dark", theme: nordTheme },
    false,
  );
  assert.equal(forcedDark.id, "nord-dark");
});

test("applyThemeToDocument propagates tokens to gota, console, and kdoc vars", () => {
  const el = makeFakeElement();
  applyThemeToDocument(nordTheme, el as unknown as HTMLElement);

  assert.equal(el.attrs.get("data-gota-theme-id"), "nord-dark");
  assert.equal(el.attrs.get("data-gota-theme-mode"), "dark");
  assert.equal(el.style.colorScheme, "dark");
  assert.equal(el.props.get("--gota-bg"), "#2e3440");
  assert.equal(el.props.get("--gota-accent"), "#88c0d0");
  assert.equal(el.props.get("--console-surface"), "#2e3440");
  assert.equal(el.props.get("--console-accent-channels"), "136 192 208");
  assert.equal(el.props.get("--kdoc-page"), "#2e3440");
  assert.equal(el.props.get("--kdoc-editor-page"), "#2e3440");
  assert.equal(el.props.get("--kdoc-editor-inline-code-bg"), "#272c36");
  assert.equal(el.props.get("--kdoc-editor-table-header-bg"), "#272c36");
  assert.equal(el.props.get("--kdoc-table-header-bg"), "#272c36");
  assert.equal(el.props.get("--console-inline-code-bg"), "#272c36");
  assert.equal(el.props.get("--console-code-bg"), DEFAULT_DARK_THEME.tokens.code_bg);
  assert.equal(el.props.get("--kdoc-editor-tok-kw"), "#81a1c1");
  assert.equal(el.props.get("--kdoc-editor-tok-str"), DEFAULT_DARK_THEME.tokens.tok_str);
  assert.equal(el.props.get("--secondary"), "#272c36");
  assert.equal(el.props.get("--accent-foreground"), "#eceff4");
  assert.equal(el.props.get("--card"), "#2e3440");
  assert.equal(el.props.get("--popover"), "#2e3440");
  assert.equal(el.props.get("--muted-foreground"), "#a5b1c2");
  assert.equal(el.props.get("--kdoc-tok-kw"), "#81a1c1");
  assert.equal(el.props.get("--gota-code-bg"), DEFAULT_DARK_THEME.tokens.code_bg);
  assert.equal(el.props.get("--gota-link"), "#88c0d0");
  // Omitted token falls back to dark base theme.
  assert.equal(el.props.get("--kdoc-tok-str"), DEFAULT_DARK_THEME.tokens.tok_str);
});

test("applyThemeToPdfViewer and applyThemeToDrawingDesigner set host Shadow DOM vars", () => {
  const pdfEl = makeFakeElement();
  applyThemeToPdfViewer(pdfEl, nordTheme);
  assert.equal(pdfEl.props.get("--pv-surface"), "#2e3440");
  assert.equal(pdfEl.props.get("--pv-primary"), "#88c0d0");
  assert.equal(pdfEl.props.get("--pv-text"), "#eceff4");
  assert.equal(pdfEl.props.get("--pv-toolbar-height"), GOTA_CHROME_METRICS.toolbarHeight);
  assert.equal(pdfEl.props.get("--pv-button-size-md"), GOTA_CHROME_METRICS.buttonSize);
  assert.equal(pdfEl.props.get("--pv-button-icon-size-md"), GOTA_CHROME_METRICS.iconSize);
  assert.equal(pdfEl.props.get("--pv-segment-padding"), "0px");
  assert.equal(pdfEl.props.get("--pv-radius-md"), GOTA_CHROME_METRICS.buttonRadius);

  const pdfChrome = buildPdfViewerChromeCSS(nordTheme);
  assert.ok(pdfChrome.includes(`height: ${GOTA_CHROME_METRICS.toolbarHeight}`));
  assert.ok(pdfChrome.includes("border: 0;"));

  // syncPdfViewerShadowChrome must not populate a detached <pdf-viewer>'s
  // shadowRoot (otherwise ensureUi() aborts because hasChildNodes() is true).
  let appended = 0;
  const fakeDoc = {
    createElement: () => ({
      setAttribute: () => {},
      textContent: "",
    }),
  } as unknown as Document;
  syncPdfViewerShadowChrome(
    {
      isConnected: false,
      shadowRoot: {
        querySelector: () => null,
        appendChild: () => {
          appended += 1;
        },
      } as unknown as ShadowRoot,
    },
    fakeDoc,
    nordTheme,
  );
  assert.equal(appended, 0);

  syncPdfViewerShadowChrome(
    {
      isConnected: true,
      shadowRoot: {
        querySelector: () => null,
        appendChild: () => {
          appended += 1;
        },
      } as unknown as ShadowRoot,
    },
    fakeDoc,
    nordTheme,
  );
  assert.equal(appended, 1);
  assert.ok(pdfChrome.includes("background: transparent;"));
  assert.ok(pdfChrome.includes(`width: ${GOTA_CHROME_METRICS.iconSize}`));

  const dbEl = makeFakeElement();
  applyThemeToDrawingDesigner(dbEl, nordTheme);
  assert.equal(dbEl.props.get("--db-surface"), "#2e3440");
  assert.equal(dbEl.props.get("--db-accent"), "#88c0d0");
  assert.equal(dbEl.props.get("--drawing-board-designer-accent"), "#88c0d0");
  assert.equal(dbEl.props.get("--drawing-board-designer-toolbar-background"), "#272c36");

  const css = buildDrawingDesignerThemeCSS(nordTheme);
  assert.ok(css.includes(".shell[data-theme='dark']"));
  assert.ok(css.includes("--db-accent: #88c0d0 !important"));
  assert.ok(css.includes("border-bottom: 1px solid #3b4252"));
  assert.ok(!css.includes(`height: ${GOTA_CHROME_METRICS.toolbarHeight}`));
  assert.ok(css.includes(`height: ${GOTA_CHROME_METRICS.buttonSize}`));
  assert.ok(css.includes(`width: ${GOTA_CHROME_METRICS.iconSize}`));
  assert.ok(css.includes(".command-title"));
  assert.ok(css.includes(`width: ${GOTA_CHROME_METRICS.paletteWidth}`));
  assert.ok(css.includes(`height: ${GOTA_CHROME_METRICS.floatingHeight}`));
  assert.ok(css.includes(".contextual-toolbar"));
});
