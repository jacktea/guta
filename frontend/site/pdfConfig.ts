import { normalizeSiteLocale } from "./i18n.ts";

export function buildReadOnlyPdfViewerConfig(
  themeMode: "light" | "dark",
  locale: string | undefined,
): Record<string, unknown> {
  const normalizedLocale = normalizeSiteLocale(locale) === "en" ? "en-US" : "zh-CN";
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
      rightPanelVisible: false,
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
  };
}
