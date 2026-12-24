import { normalizeSiteLocale } from "./i18n.ts";

export interface ReadOnlyPdfViewerConfigOptions {
  hasAnnotations?: boolean;
}

export function buildReadOnlyPdfViewerConfig(
  themeMode: "light" | "dark",
  locale: string | undefined,
  options?: ReadOnlyPdfViewerConfigOptions,
): Record<string, unknown> {
  const normalizedLocale = normalizeSiteLocale(locale) === "en" ? "en-US" : "zh-CN";
  const hasAnnotations = Boolean(options?.hasAnnotations);
  return {
    persistence: "none",
    locale: normalizedLocale,
    theme: themeMode,
    permissions: {
      documentMode: "preview",
    },
    annotations: {
      editable: false,
      deletable: false,
      autoSave: false,
    },
    features: {
      annotations: true,
      comments: true,
      watermarks: false,
      export: true,
      print: true,
      thumbnails: true,
      outline: true,
      documentInfo: true,
      pageEditing: false,
      history: false,
      zoom: true,
      rotation: true,
      textSelection: true,
      keyboardShortcuts: true,
      dragAndDrop: false,
    },
    layout: {
      toolbarPosition: "top",
      leftPanelVisible: true,
      rightPanelVisible: hasAnnotations,
      pageIndicator: true,
      header: false,
    },
    toolbar: {
      openFile: false,
      modeSwitcher: false,
      themeToggle: false,
      saveExport: false,
      zoomControls: true,
      scaleModeSelector: true,
      rotateButton: true,
    },
    layoutMode: {
      layout: "full",
      pageIndicator: {
        items: ["pageNo", "sep", "pageTotal"],
      },
      header: {
        visible: false,
        modes: ["preview"],
        buttons: [],
      },
      modes: {
        preview: {
          toolbar: [
            { key: "sidebar", pos: "left" },
            {
              pos: "center",
              container: "segment",
              children: [
                { key: "select", pos: "center" },
                { key: "pan", pos: "center" },
              ],
            },
            { key: "zoomControls", pos: "center" },
            {
              pos: "center",
              container: "segment",
              children: [
                { key: "fitPage", pos: "center" },
                { key: "fitWidth", pos: "center" },
                { key: "fitActual", pos: "center" },
              ],
            },
            { key: "rotate", pos: "center" },
            { key: "annotations", pos: "right" },
            { key: "info", pos: "right" },
          ],
          features: {
            annotation: false,
            pageEditing: false,
          },
        },
      },
    },
  };
}
