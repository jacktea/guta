export type SiteLocale = "zh" | "en";

export interface SiteTexts {
  locale: SiteLocale;
  searchPlaceholder: string;
  searchButton: string;
  searchNoResults: string;
  searchLoading: string;
  searchError: string;
  searchHint: string;
  searchClose: string;
  themeSystem: string;
  themeLight: string;
  themeDark: string;
  menuToggle: string;
  toggleSidebar: string;
  navTitle: string;
  tagsTitle: string;
  tocTitle: string;
  linksPanelTitle: string;
  docInfoTitle: string;
  homeLabel: string;
  overviewDocs: string;
  overviewFolders: string;
  overviewTags: string;
  overviewObjects: string;
  emptySiteTitle: string;
  emptySiteBody: string;
  updatedAt: string;
  childrenTitle: string;
  outlinksTitle: string;
  backlinksTitle: string;
  folderEmpty: string;
  tagPrefix: string;
  tagEmpty: string;
  missingObjectTitle: string;
  missingObjectBody: string;
  degradedPrefix: string;
  download: string;
  downloadPdf: string;
  zoomIn: string;
  zoomOut: string;
  zoomReset: string;
  drawingMissing: string;
  pdfMissing: string;
  pdfLoading: string;
  pdfLoadError: string;
  pdfAnnotationError: string;
  fileMissing: string;
  fileMetaType: string;
  fileMetaMime: string;
  fileMetaSize: string;
  fileMetaSha256: string;
  fileExcerptTitle: string;
  docLoadError: string;
  siteLoadError: string;
  loading: string;
  retry: string;
  lightboxClose: string;
  lightboxTitle: string;
  lightboxCloseBtn: string;
  lightboxToolbarLabel: string;
  lightboxNoAlt: string;
  lightboxPrev: string;
  lightboxNext: string;
  lightboxRotateCcw: string;
  lightboxRotateCw: string;
  lightboxReset: string;
  lightboxResetTitle: string;
  lightboxZoomResetLabel: string;
  lightboxZoomResetTitle: string;
  lightboxLoadError: string;
  copyCode: string;
  copiedCode: string;
  wrapCode: string;
  unwrapCode: string;
  collapseCode: string;
  expandCode: string;
  expandFolder: string;
  collapseFolder: string;
}

const ZH_TEXTS: SiteTexts = {
  locale: "zh",
  searchPlaceholder: "搜索文档标题、标签或正文…",
  searchButton: "搜索",
  searchNoResults: "未找到匹配文档",
  searchLoading: "正在加载搜索索引…",
  searchError: "搜索索引加载失败",
  searchHint: "↑↓ 选择 · Enter 打开 · Esc 关闭",
  searchClose: "关闭搜索",
  themeSystem: "跟随系统",
  themeLight: "浅色模式",
  themeDark: "深色模式",
  menuToggle: "目录",
  toggleSidebar: "展开/收起侧边栏",
  navTitle: "导航",
  tagsTitle: "标签",
  tocTitle: "本页目录",
  linksPanelTitle: "文档信息与链接",
  docInfoTitle: "信息与链接",
  homeLabel: "首页",
  overviewDocs: "文档",
  overviewFolders: "目录",
  overviewTags: "标签",
  overviewObjects: "对象",
  emptySiteTitle: "暂无可发布文档",
  emptySiteBody: "当前站点不包含任何已发布的文档。",
  updatedAt: "更新于",
  childrenTitle: "子文档与目录",
  outlinksTitle: "出链",
  backlinksTitle: "反向链接",
  folderEmpty: "此目录下暂无内容。",
  tagPrefix: "标签",
  tagEmpty: "该标签下暂无文档。",
  missingObjectTitle: "部分资源未包含",
  missingObjectBody: "以下引用的对象在发布时未能获取，已显示占位提示。",
  degradedPrefix: "降级展示：",
  download: "下载文件",
  downloadPdf: "下载 PDF",
  zoomIn: "放大",
  zoomOut: "缩小",
  zoomReset: "重置视图",
  drawingMissing: "画板预览资源未包含。",
  pdfMissing: "PDF 文件未包含。",
  pdfLoading: "正在加载 PDF 阅读器…",
  pdfLoadError: "PDF 加载失败",
  pdfAnnotationError: "批注数据加载失败，仅展示原始 PDF。",
  fileMissing: "文件资源未包含。",
  fileMetaType: "文档类型",
  fileMetaMime: "MIME 类型",
  fileMetaSize: "文件大小",
  fileMetaSha256: "SHA-256",
  fileExcerptTitle: "内容摘要",
  docLoadError: "文档加载失败",
  siteLoadError: "站点数据加载失败",
  loading: "正在加载…",
  retry: "重试",
  lightboxClose: "关闭预览",
  lightboxTitle: "图片预览",
  lightboxCloseBtn: "关闭 (Esc)",
  lightboxToolbarLabel: "预览缩放与旋转控制",
  lightboxNoAlt: "(无 AltText)",
  lightboxPrev: "上一张",
  lightboxNext: "下一张",
  lightboxRotateCcw: "向左旋转 90°",
  lightboxRotateCw: "向右旋转 90°",
  lightboxReset: "重置",
  lightboxResetTitle: "重置大小、位置与旋转 (0)",
  lightboxZoomResetLabel: "重置大小",
  lightboxZoomResetTitle: "点击重置大小与位置 (0)",
  lightboxLoadError: "图片加载失败",
  copyCode: "复制代码",
  copiedCode: "已复制",
  wrapCode: "自动折行",
  unwrapCode: "取消折行",
  collapseCode: "折叠代码",
  expandCode: "展开代码",
  expandFolder: "展开",
  collapseFolder: "折叠",
};

const EN_TEXTS: SiteTexts = {
  locale: "en",
  searchPlaceholder: "Search titles, tags, or content…",
  searchButton: "Search",
  searchNoResults: "No matching documents",
  searchLoading: "Loading search index…",
  searchError: "Failed to load search index",
  searchHint: "↑↓ Navigate · Enter Open · Esc Close",
  searchClose: "Close search",
  themeSystem: "System theme",
  themeLight: "Light mode",
  themeDark: "Dark mode",
  menuToggle: "Menu",
  toggleSidebar: "Toggle sidebar",
  navTitle: "Navigation",
  tagsTitle: "Tags",
  tocTitle: "On this page",
  linksPanelTitle: "Document info & links",
  docInfoTitle: "Info & links",
  homeLabel: "Home",
  overviewDocs: "Documents",
  overviewFolders: "Folders",
  overviewTags: "Tags",
  overviewObjects: "Objects",
  emptySiteTitle: "No published documents",
  emptySiteBody: "This static site does not contain any published documents yet.",
  updatedAt: "Updated",
  childrenTitle: "Sub-pages",
  outlinksTitle: "Links",
  backlinksTitle: "Backlinks",
  folderEmpty: "This folder is empty.",
  tagPrefix: "Tag",
  tagEmpty: "No documents with this tag.",
  missingObjectTitle: "Some assets are missing",
  missingObjectBody: "Referenced objects could not be included during publishing.",
  degradedPrefix: "Degraded view: ",
  download: "Download",
  downloadPdf: "Download PDF",
  zoomIn: "Zoom in",
  zoomOut: "Zoom out",
  zoomReset: "Reset view",
  drawingMissing: "Drawing preview asset is missing.",
  pdfMissing: "PDF asset is missing.",
  pdfLoading: "Loading PDF viewer…",
  pdfLoadError: "Failed to load PDF",
  pdfAnnotationError: "Failed to load annotations; showing raw PDF only.",
  fileMissing: "File asset is missing.",
  fileMetaType: "Document type",
  fileMetaMime: "MIME type",
  fileMetaSize: "File size",
  fileMetaSha256: "SHA-256",
  fileExcerptTitle: "Extracted summary",
  docLoadError: "Failed to load document",
  siteLoadError: "Failed to load site data",
  loading: "Loading…",
  retry: "Retry",
  lightboxClose: "Close preview",
  lightboxTitle: "Image preview",
  lightboxCloseBtn: "Close (Esc)",
  lightboxToolbarLabel: "Preview zoom and rotation controls",
  lightboxNoAlt: "(No AltText)",
  lightboxPrev: "Previous image",
  lightboxNext: "Next image",
  lightboxRotateCcw: "Rotate left 90°",
  lightboxRotateCw: "Rotate right 90°",
  lightboxReset: "Reset",
  lightboxResetTitle: "Reset zoom, position and rotation (0)",
  lightboxZoomResetLabel: "Reset zoom",
  lightboxZoomResetTitle: "Click to reset zoom and position (0)",
  lightboxLoadError: "Failed to load image",
  copyCode: "Copy code",
  copiedCode: "Copied",
  wrapCode: "Wrap lines",
  unwrapCode: "Unwrap lines",
  collapseCode: "Collapse code",
  expandCode: "Expand code",
  expandFolder: "Expand",
  collapseFolder: "Collapse",
};

export function normalizeSiteLocale(locale: string | undefined): SiteLocale {
  return String(locale ?? "").toLowerCase().startsWith("en") ? "en" : "zh";
}

export function getSiteTexts(locale: string | undefined): SiteTexts {
  return normalizeSiteLocale(locale) === "en" ? EN_TEXTS : ZH_TEXTS;
}

export function formatBytes(bytes: number | undefined): string {
  if (typeof bytes !== "number" || !Number.isFinite(bytes) || bytes < 0) return "—";
  if (bytes < 1024) return `${bytes} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = bytes / 1024;
  let unitIdx = 0;
  while (value >= 1024 && unitIdx < units.length - 1) {
    value /= 1024;
    unitIdx += 1;
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[unitIdx]}`;
}

export function formatDate(iso: string | undefined, locale: SiteLocale): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  try {
    return date.toLocaleDateString(locale === "en" ? "en-US" : "zh-CN", {
      year: "numeric",
      month: "short",
      day: "numeric",
    });
  } catch {
    return iso.slice(0, 10);
  }
}
