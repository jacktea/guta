// Shared theme token types and live DOM/Shadow-DOM application helpers.
// Mirrors internal/desktop/theme_registry.go so every WebView editor and
// preview component (KDoc, Diff, Markdown/CodeMirror, PDF, Drawing Board)
// stays visually synchronized with the selected built-in or custom theme.

export interface ThemeTokens {
  background: string;
  surface: string;
  surface_hover: string;
  surface_pressed: string;
  border: string;
  border_strong?: string;
  canvas?: string;
  text: string;
  text_muted: string;
  accent: string;
  accent_hover: string;
  accent_pressed: string;
  accent_text: string;
  inactive_accent?: string;
  selection?: string;
  focus?: string;
  danger?: string;
  warning?: string;
  success?: string;
  scrollbar?: string;
  link?: string;
  quote_bg?: string;
  quote_border?: string;
  code_bg?: string;
  code_bar?: string;
  code_border?: string;
  code_text?: string;
  code_muted?: string;
  tok_kw?: string;
  tok_str?: string;
  tok_num?: string;
  tok_com?: string;
  tok_fn?: string;
  tok_key?: string;
  tok_pun?: string;
}

export interface ThemeDefinition {
  id: string;
  name: string;
  name_zh?: string;
  name_en?: string;
  description?: string;
  mode: "light" | "dark";
  builtin?: boolean;
  tokens: ThemeTokens;
}

export interface HostPreferencesPayload {
  locale?: string;
  theme_mode?: string;
  themeMode?: string;
  theme_id?: string;
  themeId?: string;
  theme?: ThemeDefinition | null;
  light_theme_id?: string;
  lightThemeId?: string;
  light_theme?: ThemeDefinition | null;
  lightTheme?: ThemeDefinition | null;
  dark_theme_id?: string;
  darkThemeId?: string;
  dark_theme?: ThemeDefinition | null;
  darkTheme?: ThemeDefinition | null;
}

export const DEFAULT_LIGHT_THEME: ThemeDefinition = {
  id: "obsidian-light",
  name: "Obsidian Light",
  mode: "light",
  builtin: true,
  tokens: {
    background: "#ffffff",
    surface: "#f6f6f6",
    surface_hover: "#eaeaea",
    surface_pressed: "#e0e0e0",
    border: "#e4e4e4",
    border_strong: "#c8cdd3",
    canvas: "#f1f2f4",
    text: "#222222",
    text_muted: "#6b7280",
    accent: "#7c3aed",
    accent_hover: "#6d28d9",
    accent_pressed: "#5b21b6",
    accent_text: "#ffffff",
    inactive_accent: "#8b8b8b",
    selection: "rgba(124, 58, 237, 0.16)",
    focus: "rgba(124, 58, 237, 0.48)",
    danger: "#dc2626",
    warning: "#d97706",
    success: "#16a34a",
    scrollbar: "rgba(0, 0, 0, 0.22)",
    link: "#6d28d9",
    quote_bg: "#f8f7fc",
    quote_border: "#a78bfa",
    code_bg: "#f6f8fa",
    code_bar: "#eef1f4",
    code_border: "#d0d7de",
    code_text: "#1f2328",
    code_muted: "#59636e",
    tok_kw: "#cf222e",
    tok_str: "#0a3069",
    tok_num: "#0550ae",
    tok_com: "#6e7781",
    tok_fn: "#6d28d9",
    tok_key: "#116329",
    tok_pun: "#24292f",
  },
};

export const DEFAULT_DARK_THEME: ThemeDefinition = {
  id: "obsidian-dark",
  name: "Obsidian Dark",
  mode: "dark",
  builtin: true,
  tokens: {
    background: "#1e1e1e",
    surface: "#262626",
    surface_hover: "#303030",
    surface_pressed: "#383838",
    border: "#363636",
    border_strong: "#4a4a50",
    canvas: "#18181a",
    text: "#dadada",
    text_muted: "#999999",
    accent: "#8b5cf6",
    accent_hover: "#a78bfa",
    accent_pressed: "#7c3aed",
    accent_text: "#ffffff",
    inactive_accent: "#6e6e6e",
    selection: "rgba(139, 92, 246, 0.28)",
    focus: "rgba(139, 92, 246, 0.55)",
    danger: "#ef4444",
    warning: "#f59e0b",
    success: "#22c55e",
    scrollbar: "rgba(255, 255, 255, 0.22)",
    link: "#a78bfa",
    quote_bg: "rgba(139, 92, 246, 0.10)",
    quote_border: "#8b5cf6",
    code_bg: "#161b22",
    code_bar: "#1f242c",
    code_border: "#30363d",
    code_text: "#e6edf3",
    code_muted: "#8b949e",
    tok_kw: "#ff7b72",
    tok_str: "#a5d6ff",
    tok_num: "#79c0ff",
    tok_com: "#8b949e",
    tok_fn: "#d2a8ff",
    tok_key: "#7ee787",
    tok_pun: "#c9d1d9",
  },
};

export function normalizeHexChannels(color: string, fallback: string): string {
  const c = color.trim().toLowerCase();
  if (c.startsWith("#")) {
    const h = c.slice(1);
    if (h.length === 3) {
      const r = Number.parseInt(h[0] + h[0], 16);
      const g = Number.parseInt(h[1] + h[1], 16);
      const b = Number.parseInt(h[2] + h[2], 16);
      if (Number.isFinite(r) && Number.isFinite(g) && Number.isFinite(b)) {
        return `${r} ${g} ${b}`;
      }
    }
    if (h.length === 6 || h.length === 8) {
      const r = Number.parseInt(h.slice(0, 2), 16);
      const g = Number.parseInt(h.slice(2, 4), 16);
      const b = Number.parseInt(h.slice(4, 6), 16);
      if (Number.isFinite(r) && Number.isFinite(g) && Number.isFinite(b)) {
        return `${r} ${g} ${b}`;
      }
    }
  }
  const rgb = /^rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)/.exec(c);
  if (rgb) {
    return `${Math.round(Number(rgb[1]))} ${Math.round(Number(rgb[2]))} ${Math.round(Number(rgb[3]))}`;
  }
  return fallback;
}

export function detectSystemPrefersDark(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return false;
  }
  try {
    return window.matchMedia("(prefers-color-scheme: dark)").matches;
  } catch {
    return false;
  }
}

export function resolveEffectiveTheme(
  input: {
    themeMode?: string;
    theme?: ThemeDefinition | null;
    lightTheme?: ThemeDefinition | null;
    darkTheme?: ThemeDefinition | null;
  },
  prefersDark?: boolean,
): ThemeDefinition {
  const mode = String(input.themeMode ?? "system").trim().toLowerCase();
  if (mode === "dark") {
    return input.darkTheme ?? (input.theme?.mode === "dark" ? input.theme : DEFAULT_DARK_THEME);
  }
  if (mode === "light") {
    return input.lightTheme ?? (input.theme?.mode === "light" ? input.theme : DEFAULT_LIGHT_THEME);
  }
  const dark = prefersDark ?? detectSystemPrefersDark();
  return dark
    ? (input.darkTheme ?? DEFAULT_DARK_THEME)
    : (input.lightTheme ?? DEFAULT_LIGHT_THEME);
}

/** Merge a potentially partial theme with its light/dark fallback tokens. */
export function completeThemeTokens(theme: ThemeDefinition): Required<ThemeTokens> {
  const base = (theme.mode === "dark" ? DEFAULT_DARK_THEME : DEFAULT_LIGHT_THEME).tokens;
  const t = theme.tokens;
  return {
    background: t.background || base.background,
    surface: t.surface || base.surface,
    surface_hover: t.surface_hover || base.surface_hover,
    surface_pressed: t.surface_pressed || base.surface_pressed,
    border: t.border || base.border,
    border_strong: t.border_strong || t.border || base.border_strong || base.border,
    canvas: t.canvas || t.surface || base.canvas || base.surface,
    text: t.text || base.text,
    text_muted: t.text_muted || base.text_muted,
    accent: t.accent || base.accent,
    accent_hover: t.accent_hover || t.accent || base.accent_hover,
    accent_pressed: t.accent_pressed || t.accent_hover || base.accent_pressed,
    accent_text: t.accent_text || base.accent_text,
    inactive_accent: t.inactive_accent || base.inactive_accent || t.text_muted || base.text_muted,
    selection: t.selection || base.selection || "rgba(124, 58, 237, 0.18)",
    focus: t.focus || base.focus || "rgba(124, 58, 237, 0.45)",
    danger: t.danger || base.danger || "#dc2626",
    warning: t.warning || base.warning || "#d97706",
    success: t.success || base.success || "#16a34a",
    scrollbar: t.scrollbar || base.scrollbar || "rgba(0, 0, 0, 0.22)",
    link: t.link || t.accent || base.link || base.accent,
    quote_bg: t.quote_bg || t.surface || base.quote_bg || base.surface,
    quote_border: t.quote_border || t.accent || base.quote_border || base.accent,
    code_bg: t.code_bg || base.code_bg || base.surface,
    code_bar: t.code_bar || base.code_bar || base.surface_hover,
    code_border: t.code_border || t.border || base.code_border || base.border,
    code_text: t.code_text || base.code_text || base.text,
    code_muted: t.code_muted || base.code_muted || base.text_muted,
    tok_kw: t.tok_kw || base.tok_kw || "#cf222e",
    tok_str: t.tok_str || base.tok_str || "#0a3069",
    tok_num: t.tok_num || base.tok_num || "#0550ae",
    tok_com: t.tok_com || base.tok_com || "#6e7781",
    tok_fn: t.tok_fn || base.tok_fn || "#6d28d9",
    tok_key: t.tok_key || base.tok_key || "#116329",
    tok_pun: t.tok_pun || base.tok_pun || "#24292f",
  };
}

function setVars(el: { style?: { setProperty?: (k: string, v: string) => void } } | null | undefined, vars: Record<string, string>): void {
  const setProp = el?.style?.setProperty;
  if (typeof setProp !== "function") return;
  for (const [key, value] of Object.entries(vars)) {
    setProp.call(el!.style, key, value);
  }
}

/**
 * Apply the resolved theme to document.documentElement so all light-DOM
 * components (KDoc editor, KDoc diff, Document AI modal, Markdown editor &
 * preview, Link picker, Backlinks panel, File cards) update immediately.
 */
export function applyThemeToDocument(
  theme: ThemeDefinition,
  rootEl?: HTMLElement | null,
): void {
  const target =
    rootEl ?? (typeof document !== "undefined" ? document.documentElement : null);
  if (!target) return;
  const tk = completeThemeTokens(theme);
  const surfaceChannels = normalizeHexChannels(
    tk.background,
    theme.mode === "dark" ? "30 30 30" : "255 255 255",
  );
  const accentChannels = normalizeHexChannels(
    tk.accent,
    theme.mode === "dark" ? "139 92 246" : "124 58 237",
  );

  target.setAttribute?.("data-gota-theme-id", theme.id);
  target.setAttribute?.("data-gota-theme-mode", theme.mode);
  if (target.style) {
    target.style.colorScheme = theme.mode;
  }

  setVars(target, {
    "--gota-bg": tk.background,
    "--gota-bg-secondary": tk.surface,
    "--gota-surface-channels": surfaceChannels,
    "--gota-surface-hover": tk.surface_hover,
    "--gota-surface-pressed": tk.surface_pressed,
    "--gota-border": tk.border,
    "--gota-border-strong": tk.border_strong,
    "--gota-canvas": tk.canvas,
    "--gota-fg": tk.text,
    "--gota-muted": tk.text_muted,
    "--gota-accent": tk.accent,
    "--gota-accent-hover": tk.accent_hover,
    "--gota-accent-pressed": tk.accent_pressed,
    "--gota-accent-channels": accentChannels,
    "--gota-accent-soft": tk.selection,
    "--gota-accent-fg": tk.accent_text,
    "--gota-focus": tk.focus,
    "--gota-danger": tk.danger,
    "--gota-warning": tk.warning,
    "--gota-success": tk.success,
    "--gota-scrollbar-thumb": tk.scrollbar,
    "--gota-scrollbar-thumb-hover": tk.text_muted,
    "--gota-link": tk.link,
    "--gota-quote-bg": tk.quote_bg,
    "--gota-quote-border": tk.quote_border,
    "--gota-code-bg": tk.code_bg,
    "--gota-code-bar": tk.code_bar,
    "--gota-code-border": tk.code_border,
    "--gota-code-text": tk.code_text,
    "--gota-code-muted": tk.code_muted,
    "--gota-tok-kw": tk.tok_kw,
    "--gota-tok-str": tk.tok_str,
    "--gota-tok-num": tk.tok_num,
    "--gota-tok-com": tk.tok_com,
    "--gota-tok-fn": tk.tok_fn,
    "--gota-tok-key": tk.tok_key,
    "--gota-tok-pun": tk.tok_pun,

    // DocFabric / KDocEditor shared tokens (consumed natively by theme.css)
    "--console-surface": tk.background,
    "--console-surface-channels": surfaceChannels,
    "--console-sidebar": tk.surface,
    "--console-canvas": tk.canvas,
    "--console-hover": tk.surface_hover,
    "--console-selected": tk.selection,
    "--console-selection-line": tk.border_strong,
    "--console-line": tk.border,
    "--console-control-line": tk.border_strong,
    "--console-ink": tk.text,
    "--console-secondary": tk.text,
    "--console-muted": tk.text_muted,
    "--console-accent": tk.accent,
    "--console-accent-strong": tk.accent_hover,
    "--console-accent-channels": accentChannels,
    "--console-on-accent": tk.accent_text,
    "--console-inline-code-bg": tk.surface,
    "--console-inline-code-border": tk.border,
    "--console-code-bg": tk.code_bg,
    "--console-code-bar": tk.code_bar,
    "--console-code-border": tk.code_border,
    "--console-code-text": tk.code_text,
    "--console-code-muted": tk.code_muted,
    "--console-code-copied-fg": tk.success,
    "--background": tk.background,
    "--foreground": tk.text,
    "--card": tk.background,
    "--popover": tk.background,
    "--popover-foreground": tk.text,
    "--secondary": tk.surface,
    "--secondary-foreground": tk.text,
    "--accent": tk.selection,
    "--accent-foreground": tk.text,
    "--muted": tk.surface,
    "--muted-foreground": tk.text_muted,
    "--border": tk.border,
    "--primary": tk.accent,
    "--ring": tk.focus,
    "--destructive": tk.danger,
    "--warning": tk.warning,

    // Standalone KDoc editor code & syntax tokens (inherited through theme.css)
    "--kdoc-editor-code-bg": tk.code_bg,
    "--kdoc-editor-code-bar": tk.code_bar,
    "--kdoc-editor-code-border": tk.code_border,
    "--kdoc-editor-code-text": tk.code_text,
    "--kdoc-editor-code-muted": tk.code_muted,
    "--kdoc-editor-code-copied-fg": tk.success,
    "--kdoc-editor-tok-kw": tk.tok_kw,
    "--kdoc-editor-tok-str": tk.tok_str,
    "--kdoc-editor-tok-num": tk.tok_num,
    "--kdoc-editor-tok-com": tk.tok_com,
    "--kdoc-editor-tok-fn": tk.tok_fn,
    "--kdoc-editor-tok-key": tk.tok_key,
    "--kdoc-editor-tok-pun": tk.tok_pun,

    // Standalone KDoc editor & body tokens
    "--kdoc-editor-page": tk.background,
    "--kdoc-editor-surface": tk.background,
    "--kdoc-editor-surface-channels": surfaceChannels,
    "--kdoc-editor-recessed": tk.surface,
    "--kdoc-editor-subtle": tk.canvas,
    "--kdoc-editor-hover": tk.surface_hover,
    "--kdoc-editor-selected": tk.selection,
    "--kdoc-editor-selection-border": tk.border_strong,
    "--kdoc-editor-border": tk.border,
    "--kdoc-editor-control-border": tk.border_strong,
    "--kdoc-editor-text": tk.text,
    "--kdoc-editor-secondary": tk.text,
    "--kdoc-editor-muted": tk.text_muted,
    "--kdoc-editor-placeholder": tk.text_muted,
    "--kdoc-editor-accent": tk.accent,
    "--kdoc-editor-accent-strong": tk.accent_hover,
    "--kdoc-editor-accent-channels": accentChannels,
    "--kdoc-editor-accent-fg": tk.accent_text,
    "--kdoc-editor-link": tk.link,
    "--kdoc-editor-inline-code-bg": tk.surface,
    "--kdoc-editor-inline-code-border": tk.border,
    "--kdoc-editor-table-header-bg": tk.surface,
    "--kdoc-editor-table-border": tk.border,
    "--kdoc-editor-quote-bg": tk.quote_bg,
    "--kdoc-editor-quote-border": tk.quote_border,
    "--kdoc-editor-tabs-bg": tk.background,
    "--kdoc-editor-tabs-bar-bg": tk.surface,
    "--kdoc-editor-tabs-border": tk.border,
    "--kdoc-editor-tabs-text": tk.text_muted,
    "--kdoc-editor-tabs-hover-bg": tk.surface_hover,
    "--kdoc-editor-tabs-active-bg": tk.background,
    "--kdoc-editor-tabs-active-color": tk.accent,
    "--kdoc-editor-tabs-active-indicator": tk.accent,
    "--kdoc-editor-details-bg": tk.background,
    "--kdoc-editor-details-border": tk.border,
    "--kdoc-editor-details-summary-hover": tk.accent,
    "--kdoc-editor-snippet-bg": tk.surface,
    "--kdoc-editor-snippet-border": tk.border,
    "--kdoc-editor-snippet-label-color": tk.text_muted,
    "--kdoc-editor-snippet-badge-bg": tk.selection,
    "--kdoc-editor-snippet-badge-fg": tk.accent,
    "--kdoc-editor-snippet-action-bg": tk.background,
    "--kdoc-editor-snippet-action-border": tk.border_strong,
    "--kdoc-editor-snippet-action-fg": tk.text,
    "--kdoc-editor-ref-bg": tk.background,
    "--kdoc-editor-ref-border": tk.border,
    "--kdoc-editor-ref-badge-bg": tk.selection,
    "--kdoc-editor-ref-badge-fg": tk.accent,
    "--kdoc-editor-attachment-bg": tk.background,
    "--kdoc-editor-attachment-border": tk.border,
    "--kdoc-editor-step-bg": tk.selection,
    "--kdoc-editor-step-color": tk.accent,
    "--kdoc-editor-step-border": tk.border_strong,
    "--kdoc-editor-step-line": tk.border_strong,
    "--kdoc-editor-math-hover-bg": tk.surface_hover,
    "--kdoc-editor-anchor-highlight-bg": tk.selection,

    // Standalone KDoc body & syntax tokens
    "--kdoc-bg": tk.background,
    "--kdoc-fg": tk.text,
    "--kdoc-text": tk.text,
    "--kdoc-muted": tk.text_muted,
    "--kdoc-border": tk.border,
    "--kdoc-container": tk.surface,
    "--kdoc-page": tk.background,
    "--kdoc-brand": tk.accent,
    "--kdoc-link": tk.link,
    "--kdoc-inline-bg": tk.surface,
    "--kdoc-inline-border": tk.border,
    "--kdoc-table-header-bg": tk.surface,
    "--kdoc-table-border": tk.border,
    "--kdoc-code-bg": tk.code_bg,
    "--kdoc-code-bar": tk.code_bar,
    "--kdoc-code-border": tk.code_border,
    "--kdoc-code-text": tk.code_text,
    "--kdoc-code-muted": tk.code_muted,
    "--kdoc-code-badge-bg": tk.surface_hover,
    "--kdoc-code-btn-hover": tk.surface_hover,
    "--kdoc-code-btn-active-bg": tk.selection,
    "--kdoc-code-btn-active-fg": tk.accent,
    "--kdoc-code-copied-fg": tk.success,
    "--kdoc-quote-border": tk.quote_border,
    "--kdoc-quote-bg": tk.quote_bg,
    "--kdoc-anchor-highlight-bg": tk.selection,
    "--kdoc-tok-kw": tk.tok_kw,
    "--kdoc-tok-str": tk.tok_str,
    "--kdoc-tok-num": tk.tok_num,
    "--kdoc-tok-com": tk.tok_com,
    "--kdoc-tok-fn": tk.tok_fn,
    "--kdoc-tok-key": tk.tok_key,
    "--kdoc-tok-pun": tk.tok_pun,
  });
}

/**
 * Shared compact toolbar/chrome metrics aligned with the native Go shell
 * (internal/desktop/theme.go: tabBarChromeSt 36px, navBarChromeSt 32px/px10,
 * iconBtnBase 28x28 r5, iconButton 15px).
 */
export const GOTA_CHROME_METRICS = {
  toolbarHeight: "36px",
  toolbarPaddingX: "10px",
  groupGap: "6px",
  itemGap: "2px",
  buttonSize: "28px",
  buttonSizeSm: "22px",
  buttonSizeLg: "32px",
  iconSize: "15px",
  iconSizeSm: "13px",
  iconSizeLg: "17px",
  buttonRadius: "5px",
  inputHeight: "26px",
  panelTabsWidth: "36px",
  floatingHeight: "32px",
  floatingButtonSize: "26px",
  paletteWidth: "42px",
  paletteButtonSize: "32px",
  paletteIconSize: "16px",
} as const;

/**
 * Push theme tokens and compact chrome metrics directly onto a <pdf-viewer>
 * host element so they override Shadow DOM :host([theme=...]) declarations.
 */
export function applyThemeToPdfViewer(
  el: { style?: { setProperty?: (k: string, v: string) => void } } | null | undefined,
  theme: ThemeDefinition,
): void {
  if (!el) return;
  const tk = completeThemeTokens(theme);
  const m = GOTA_CHROME_METRICS;
  setVars(el, {
    "--pv-bg": tk.canvas,
    "--pv-surface": tk.background,
    "--pv-surface-2": tk.surface,
    "--pv-surface-3": tk.surface_hover,
    "--pv-border": tk.border,
    "--pv-border-strong": tk.border_strong,
    "--pv-text": tk.text,
    "--pv-muted": tk.text_muted,
    "--pv-muted-strong": tk.text,
    "--pv-primary": tk.accent,
    "--pv-primary-strong": tk.accent_hover,
    "--pv-primary-contrast": tk.accent_text,
    "--pv-danger": tk.danger,
    "--pv-canvas-bg": tk.canvas,
    "--pv-card": tk.background,
    "--pv-input-bg": tk.surface,
    "--pv-input-border": tk.border,
    "--pv-input-text": tk.text,
    "--pv-thread-bg": tk.surface,
    "--pv-thread-header-bg": tk.surface_hover,
    "--pv-thread-border": tk.border,
    "--pv-thread-text": tk.text,
    "--pv-thread-reply-border": tk.border,
    "--pv-as-item-title-color": tk.accent,
    "--pv-comment-author-color": tk.text,
    "--pv-comment-text-color": tk.text,
    "--pv-comment-date-color": tk.text_muted,
    "--pv-scrollbar-thumb": tk.scrollbar,
    "--pv-scrollbar-thumb-hover": tk.text_muted,
    "--pv-annotation-selected": tk.selection,
    "--pv-annotation-hover": tk.selection,

    // Compact toolbar metrics aligned with Gota native chrome & drawing board.
    "--pv-toolbar-height": m.toolbarHeight,
    "--pv-group-gap": m.groupGap,
    "--pv-panel-gap": "8px",
    "--pv-segment-padding": "0px",
    "--pv-segment-gap": m.itemGap,
    "--pv-panel-tabs-width": m.panelTabsWidth,
    "--pv-panel-tab-size": m.buttonSize,
    "--pv-panel-tab-icon-size": m.iconSize,
    "--pv-button-size-sm": m.buttonSizeSm,
    "--pv-button-size-md": m.buttonSize,
    "--pv-button-size-lg": m.buttonSizeLg,
    "--pv-button-height": m.buttonSize,
    "--pv-button-icon-size-sm": m.iconSizeSm,
    "--pv-button-icon-size-md": m.iconSize,
    "--pv-button-icon-size-lg": m.iconSizeLg,
    "--pv-button-icon-size": m.iconSize,
    "--pv-input-height": m.inputHeight,
    "--pv-radius": m.buttonRadius,
    "--pv-radius-md": m.buttonRadius,
  });
}

/**
 * Shadow DOM stylesheet injected inside <pdf-viewer> so its toolbar shell,
 * button density, icon scale, and flat dividers match Gota's native bar and
 * the drawing board designer.
 */
export function buildPdfViewerChromeCSS(theme: ThemeDefinition): string {
  const tk = completeThemeTokens(theme);
  const m = GOTA_CHROME_METRICS;
  return `
    :host {
      --pv-toolbar-height: ${m.toolbarHeight};
      --pv-group-gap: ${m.groupGap};
      --pv-segment-padding: 0px;
      --pv-segment-gap: ${m.itemGap};
      --pv-button-size-md: ${m.buttonSize};
      --pv-button-height: ${m.buttonSize};
      --pv-button-icon-size-md: ${m.iconSize};
      --pv-button-icon-size: ${m.iconSize};
      --pv-input-height: ${m.inputHeight};
      --pv-radius: ${m.buttonRadius};
      --pv-radius-md: ${m.buttonRadius};
    }
    .toolbar {
      box-sizing: border-box;
      height: ${m.toolbarHeight};
      min-height: ${m.toolbarHeight};
      padding: 0 ${m.toolbarPaddingX};
      gap: ${m.groupGap};
      background: ${tk.surface};
      border-bottom: 1px solid ${tk.border};
    }
    .toolbar-group {
      gap: ${m.groupGap};
    }
    .toolbar-segment,
    .toolbar-scale,
    .toolbar-annotation-group,
    .toolbar-annotation-tools {
      display: inline-flex;
      align-items: center;
      gap: ${m.itemGap};
      padding: 0;
      border: 0;
      border-radius: ${m.buttonRadius};
      background: transparent;
      box-shadow: none;
    }
    .toolbar-group > .toolbar-segment,
    .toolbar-group > .toolbar-scale,
    .toolbar-group > .toolbar-annotation-group,
    .toolbar-group > .toolbar-annotation-tools {
      position: relative;
    }
    .toolbar-group > * + .toolbar-segment,
    .toolbar-group > * + .toolbar-scale,
    .toolbar-group > * + .toolbar-annotation-group,
    .toolbar-group > * + .toolbar-annotation-tools,
    .toolbar-group > .toolbar-segment + *,
    .toolbar-group > .toolbar-scale + *,
    .toolbar-group > .toolbar-annotation-group + *,
    .toolbar-group > .toolbar-annotation-tools + * {
      padding-left: 6px;
      border-left: 1px solid ${tk.border};
      border-radius: 0;
    }
    .toolbar .icon-button,
    .toolbar .segment-button,
    .toolbar .pdf-toolbar-btn {
      box-sizing: border-box;
      width: ${m.buttonSize};
      min-width: ${m.buttonSize};
      height: ${m.buttonSize};
      min-height: ${m.buttonSize};
      padding: 0;
      border: 1px solid transparent;
      border-radius: ${m.buttonRadius};
      background: transparent;
      color: ${tk.text_muted};
      box-shadow: none;
      transition: background .15s ease, color .15s ease, border-color .15s ease;
    }
    .toolbar .icon-button svg,
    .toolbar .segment-button svg,
    .toolbar .pdf-toolbar-btn svg {
      width: ${m.iconSize};
      height: ${m.iconSize};
    }
    .toolbar .icon-button:hover:not(:disabled),
    .toolbar .segment-button:hover:not(:disabled),
    .toolbar .pdf-toolbar-btn:hover:not(:disabled) {
      background: ${tk.surface_hover};
      color: ${tk.text};
      box-shadow: none;
    }
    .toolbar .icon-button.active,
    .toolbar .segment-button.active,
    .toolbar .pdf-toolbar-item.active .pdf-toolbar-btn,
    .toolbar .annotation-tool.active {
      background: ${tk.selection};
      color: ${tk.accent};
      border-color: transparent;
      box-shadow: none;
    }
    .toolbar-zoom {
      display: inline-flex;
      align-items: center;
      gap: ${m.itemGap};
    }
    .zoom-input {
      box-sizing: border-box;
      width: 48px;
      height: ${m.inputHeight};
      padding: 0 4px;
      border: 1px solid ${tk.border};
      border-radius: ${m.buttonRadius};
      background: ${tk.background};
      color: ${tk.text};
      font-size: 12px;
      font-weight: 500;
      line-height: 1;
    }
    .zoom-input:hover {
      border-color: ${tk.border_strong};
    }
    .zoom-input:focus {
      border-color: ${tk.accent};
      background: ${tk.background};
    }
    .pdf-toolbar-divider {
      width: 1px;
      height: 16px;
      margin: 0 3px;
      background: ${tk.border};
    }
    .page-indicator {
      bottom: 20px;
      padding: 4px 10px;
      border-radius: 6px;
      font-size: 11px;
    }
  `;
}

/** Insert or update the injected Shadow DOM chrome stylesheet on a <pdf-viewer> element. */
export function syncPdfViewerShadowChrome(
  el: { shadowRoot?: ShadowRoot | null; isConnected?: boolean } | null | undefined,
  doc: Document,
  theme: ThemeDefinition,
): void {
  const shadow = el?.shadowRoot;
  if (!shadow || typeof shadow.querySelector !== "function") return;
  // Never inject into a detached <pdf-viewer>'s shadowRoot: its ensureUi()
  // returns early if shadowRoot.hasChildNodes() is already true on connect.
  if (el?.isConnected === false) return;
  let styleEl = shadow.querySelector('style[data-gota-chrome="1"]') as HTMLStyleElement | null;
  if (!styleEl) {
    styleEl = doc.createElement("style");
    styleEl.setAttribute("data-gota-chrome", "1");
    shadow.appendChild(styleEl);
  }
  const css = buildPdfViewerChromeCSS(theme);
  if (styleEl.textContent !== css) {
    styleEl.textContent = css;
  }
}

/**
 * Push theme tokens directly onto a <drawing-board-designer> host element so
 * they override Shadow DOM :host declarations.
 */
export function applyThemeToDrawingDesigner(
  el: { style?: { setProperty?: (k: string, v: string) => void } } | null | undefined,
  theme: ThemeDefinition,
): void {
  if (!el) return;
  const tk = completeThemeTokens(theme);
  setVars(el, {
    "--db-surface": tk.background,
    "--db-surface-secondary": tk.surface,
    "--db-panel": tk.surface,
    "--db-panel-strong": tk.surface_hover,
    "--db-border": tk.border,
    "--db-text": tk.text,
    "--db-muted": tk.text_muted,
    "--db-subtle": tk.text_muted,
    "--db-faint": tk.border_strong,
    "--db-accent": tk.accent,
    "--db-accent-strong": tk.accent_hover,
    "--db-accent-deep": tk.accent_pressed,
    "--db-accent-soft": tk.selection,
    "--db-accent-border": tk.accent,
    "--db-accent-ring": tk.focus,
    "--db-blue": tk.accent,
    "--db-danger": tk.danger,
    "--db-model-ui-text": tk.text,
    "--db-model-ui-selected": tk.accent,
    "--db-model-ui-selected-bg": tk.selection,
    "--drawing-board-designer-accent": tk.accent,
    "--drawing-board-designer-background": tk.background,
    "--drawing-board-designer-color": tk.text,
    "--drawing-board-designer-panel-background": tk.surface,
    "--drawing-board-designer-toolbar-background": tk.surface,
    "--drawing-board-designer-tree-color": tk.text,
    "--drawing-board-designer-tree-hover-bg": tk.surface_hover,
    "--drawing-board-designer-tree-selected-bg": tk.selection,
    "--drawing-board-designer-tree-selected-color": tk.accent,
  });
}

/**
 * Shadow DOM stylesheet injected inside <drawing-board-designer> so `.shell`
 * and `.shell[data-theme='light'|'dark']` use Gota's active theme tokens and
 * compact chrome metrics matching the native bar and <pdf-viewer>.
 */
export function buildDrawingDesignerThemeCSS(theme: ThemeDefinition): string {
  const tk = completeThemeTokens(theme);
  const m = GOTA_CHROME_METRICS;
  return `
    :host, .shell, .shell[data-theme='light'], .shell[data-theme='dark'] {
      --db-surface: ${tk.background} !important;
      --db-surface-secondary: ${tk.surface} !important;
      --db-panel: ${tk.surface} !important;
      --db-panel-strong: ${tk.surface_hover} !important;
      --db-border: ${tk.border} !important;
      --db-text: ${tk.text} !important;
      --db-muted: ${tk.text_muted} !important;
      --db-subtle: ${tk.text_muted} !important;
      --db-faint: ${tk.border_strong} !important;
      --db-accent: ${tk.accent} !important;
      --db-accent-strong: ${tk.accent_hover} !important;
      --db-accent-deep: ${tk.accent_pressed} !important;
      --db-accent-soft: ${tk.selection} !important;
      --db-accent-border: ${tk.accent} !important;
      --db-accent-ring: ${tk.focus} !important;
      --db-blue: ${tk.accent} !important;
      --db-danger: ${tk.danger} !important;
      --db-model-ui-text: ${tk.text} !important;
      --db-model-ui-selected: ${tk.accent} !important;
      --db-model-ui-selected-bg: ${tk.selection} !important;
      --drawing-board-designer-accent: ${tk.accent} !important;
      --drawing-board-designer-background: ${tk.background} !important;
      --drawing-board-designer-color: ${tk.text} !important;
      --drawing-board-designer-panel-background: ${tk.surface} !important;
      --drawing-board-designer-toolbar-background: ${tk.surface} !important;
      --drawing-board-designer-tree-color: ${tk.text} !important;
      --drawing-board-designer-tree-hover-bg: ${tk.surface_hover} !important;
      --drawing-board-designer-tree-selected-bg: ${tk.selection} !important;
      --drawing-board-designer-tree-selected-color: ${tk.accent} !important;
      color: ${tk.text};
      background: ${tk.background};
    }
    .canvas-stage, .canvas-scroll, .stage {
      background-color: ${tk.canvas};
    }

    /* Compact toolbar & shell aligned with Gota native chrome and <pdf-viewer>. */
    .command-bar {
      box-sizing: border-box;
      height: ${m.toolbarHeight};
      min-height: ${m.toolbarHeight};
      gap: ${m.groupGap};
      padding: 0 ${m.toolbarPaddingX};
      border-bottom: 1px solid ${tk.border};
      background: var(--drawing-board-designer-toolbar-background, ${tk.surface});
    }
    .command-group {
      gap: ${m.itemGap};
    }
    .command-group + .command-group {
      padding-left: 6px;
      border-left: 1px solid ${tk.border};
    }
    .command-group.command-group-end {
      padding-left: 0;
      border-left: 0;
    }
    .command-title {
      display: none;
    }
    .command-bar button,
    .command-bar .command-dropdown summary {
      box-sizing: border-box;
      min-width: ${m.buttonSize};
      height: ${m.buttonSize};
      min-height: ${m.buttonSize};
      gap: 4px;
      padding: 0 6px;
      border: 1px solid transparent;
      border-radius: ${m.buttonRadius};
      background: transparent;
      color: ${tk.text_muted};
      font-size: 12px;
      line-height: 1;
      box-shadow: none;
    }
    .command-bar button b,
    .command-bar .command-dropdown summary b {
      font-size: 11px;
      font-weight: 500;
    }
    .command-bar button svg,
    .command-bar .command-dropdown summary svg,
    .command-bar .command-dropdown-panel button svg,
    .contextual-toolbar button svg,
    .contextual-toolbar summary svg,
    .hierarchy-controls-compact button svg {
      width: ${m.iconSize};
      height: ${m.iconSize};
      stroke-width: 1.75;
    }
    .command-bar button:hover:not(:disabled),
    .command-bar .command-dropdown[open] summary {
      border-color: transparent;
      background: ${tk.surface_hover};
      color: ${tk.text};
    }
    .command-bar button[aria-pressed='true'],
    .command-bar button[data-active='true'],
    .command-bar button.is-active {
      border-color: transparent;
      background: ${tk.selection};
      color: ${tk.accent};
    }
    .command-bar .command-dropdown-panel {
      padding: 4px;
      border-radius: 8px;
      min-width: 160px;
    }
    .command-bar .command-dropdown-panel button {
      min-height: ${m.buttonSize};
      height: ${m.buttonSize};
      padding: 0 8px;
      border-radius: ${m.buttonRadius};
      color: ${tk.text};
    }
    .command-bar .command-dropdown-panel button:hover {
      background: ${tk.surface_hover};
      color: ${tk.text};
    }
    .command-bar .auto-layout-close {
      width: ${m.buttonSize};
      min-width: ${m.buttonSize};
      height: ${m.buttonSize};
      border-radius: ${m.buttonRadius};
    }

    /* Compact floating mini palette */
    .visual-palette-panel[data-palette-mode='mini'] {
      top: 10px;
      left: 10px;
      width: ${m.paletteWidth};
      max-width: ${m.paletteWidth};
      padding: 4px;
      border-radius: 8px;
      box-shadow: var(--db-shadow-sm);
    }
    .mini-palette {
      gap: ${m.itemGap};
    }
    .mini-palette > button,
    .mini-palette-anchor > button {
      width: ${m.paletteButtonSize};
      height: ${m.paletteButtonSize};
      min-width: ${m.paletteButtonSize};
      border-radius: ${m.buttonRadius};
    }
    .mini-palette > button svg,
    .mini-palette-anchor > button svg {
      width: ${m.paletteIconSize};
      height: ${m.paletteIconSize};
    }

    /* Compact bottom-right zoom/minimap capsule */
    .canvas-floating-toolbar {
      right: 12px;
      bottom: 12px;
      gap: 6px;
    }
    .floating-capsule {
      height: ${m.floatingHeight};
      padding: 0 3px;
      gap: 1px;
      border-radius: 6px;
      box-shadow: var(--db-shadow-sm);
    }
    .floating-divider {
      height: 14px;
      margin: 0 3px;
    }
    .floating-btn {
      min-width: ${m.floatingButtonSize};
      height: ${m.floatingButtonSize};
      padding: 0 5px;
      border-radius: ${m.buttonRadius};
      font-size: 11px;
    }
    .floating-btn-icon svg {
      width: ${m.iconSize};
      height: ${m.iconSize};
    }

    /* Compact element contextual toolbar */
    .contextual-toolbar {
      min-height: 34px;
      gap: ${m.itemGap};
      padding: 2px 4px;
      border-radius: 6px;
    }
    .contextual-toolbar > button,
    .contextual-toolbar > select,
    .contextual-toolbar > input,
    .contextual-toolbar > .font-size-combobox,
    .contextual-toolbar > .font-size-combobox > select,
    .contextual-toolbar > .font-size-combobox > input,
    .contextual-toolbar > .toolbar-popover > summary {
      height: ${m.buttonSize};
      min-height: ${m.buttonSize};
      border-radius: ${m.buttonRadius};
      font-size: 11px;
    }
    .contextual-toolbar .icon-tool,
    .contextual-toolbar .hierarchy-popover summary {
      width: ${m.buttonSize} !important;
      min-width: ${m.buttonSize} !important;
      height: ${m.buttonSize} !important;
      min-height: ${m.buttonSize} !important;
      border-radius: ${m.buttonRadius};
    }
  `;
}

/** Insert or update the injected Shadow DOM theme stylesheet on a designer element. */
export function syncDrawingDesignerShadowTheme(
  el: { shadowRoot?: ShadowRoot | null } | null | undefined,
  doc: Document,
  theme: ThemeDefinition,
): void {
  const shadow = el?.shadowRoot;
  if (!shadow || typeof shadow.querySelector !== "function") return;
  let styleEl = shadow.querySelector('style[data-gota-theme="1"]') as HTMLStyleElement | null;
  if (!styleEl) {
    styleEl = doc.createElement("style");
    styleEl.setAttribute("data-gota-theme", "1");
    shadow.appendChild(styleEl);
  }
  const css = buildDrawingDesignerThemeCSS(theme);
  if (styleEl.textContent !== css) {
    styleEl.textContent = css;
  }
}
