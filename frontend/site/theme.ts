import {
  DEFAULT_DARK_THEME,
  DEFAULT_LIGHT_THEME,
  applyThemeToDocument,
  applyThemeToPdfViewer,
  detectSystemPrefersDark,
  resolveEffectiveTheme,
  syncPdfViewerShadowChrome,
  type ThemeDefinition,
} from "../src/theme.ts";
import type { ThemePair } from "./types.ts";

export type SiteThemeMode = "system" | "light" | "dark";

const STORAGE_KEY = "guta-site-theme-mode";

export function normalizeThemeMode(raw: string | undefined | null): SiteThemeMode {
  const value = String(raw ?? "system").trim().toLowerCase();
  if (value === "light" || value === "dark") return value;
  return "system";
}

export function loadStoredThemeMode(fallback: string | undefined): SiteThemeMode {
  try {
    const saved = window.localStorage?.getItem(STORAGE_KEY);
    if (saved === "light" || saved === "dark" || saved === "system") return saved;
  } catch {
    // Ignore storage access errors in private browsing or restricted frames.
  }
  return normalizeThemeMode(fallback);
}

export function saveStoredThemeMode(mode: SiteThemeMode): void {
  try {
    window.localStorage?.setItem(STORAGE_KEY, mode);
  } catch {
    // Ignore storage access errors.
  }
}

export function cycleThemeMode(current: SiteThemeMode): SiteThemeMode {
  if (current === "system") return "light";
  if (current === "light") return "dark";
  return "system";
}

export function resolveSiteTheme(
  pair: ThemePair | undefined,
  mode: SiteThemeMode,
  prefersDark?: boolean,
): ThemeDefinition {
  const lightTheme = pair?.light ?? DEFAULT_LIGHT_THEME;
  const darkTheme = pair?.dark ?? DEFAULT_DARK_THEME;
  return resolveEffectiveTheme(
    { themeMode: mode, lightTheme, darkTheme },
    prefersDark ?? detectSystemPrefersDark(),
  );
}

export function applySiteTheme(theme: ThemeDefinition, rootEl?: HTMLElement | null): void {
  applyThemeToDocument(theme, rootEl);
  const target = rootEl ?? (typeof document !== "undefined" ? document.documentElement : null);
  target?.setAttribute?.("data-mode", theme.mode);
}

export function applySiteThemeToPdfViewer(
  el: {
    style?: { setProperty?: (k: string, v: string) => void };
    shadowRoot?: ShadowRoot | null;
    ownerDocument?: Document | null;
  } | null | undefined,
  theme: ThemeDefinition,
): void {
  applyThemeToPdfViewer(el, theme);
  const doc = el?.ownerDocument ?? (typeof document !== "undefined" ? document : null);
  if (doc) {
    syncPdfViewerShadowChrome(el, doc, theme);
  }
}
