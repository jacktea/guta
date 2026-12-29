import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { DrawingView } from "./components/DrawingView.tsx";
import { FileView } from "./components/FileView.tsx";
import {
  IconClose,
  IconDownload,
  IconInfo,
  IconLink,
  IconMonitor,
  IconMoon,
  IconPanelLeft,
  IconSearch,
  IconSun,
  NodeTypeIcon,
} from "./components/Icons.tsx";
import { KdocView } from "./components/KdocView.tsx";
import { Lightbox } from "./components/Lightbox.tsx";
import { NavTree } from "./components/NavTree.tsx";
import { PdfView } from "./components/PdfView.tsx";
import { SearchModal } from "./components/SearchModal.tsx";
import {
  collectAncestorIds,
  findSiteNode,
  flattenSiteNodes,
  loadDocPayload,
  loadSiteData,
} from "./data.ts";
import { formatBytes, formatDate, getSiteTexts } from "./i18n.ts";
import type { LightboxItem, LightboxState } from "./lightbox.ts";
import {
  buildDocRoute,
  buildFolderRoute,
  buildHomeRoute,
  buildTagRoute,
  parseHashRoute,
  type SiteRoute,
} from "./router.ts";
import { createSearchClient } from "./search.ts";
import {
  applySiteTheme,
  cycleThemeMode,
  loadStoredThemeMode,
  resolveSiteTheme,
  saveStoredThemeMode,
  type SiteThemeMode,
} from "./theme.ts";
import { activeTocIdByScroll, extractDocumentTocFromJson } from "./toc.ts";
import type { DocLink, DocPayload, SiteData } from "./types.ts";

function isPdfDoc(doc: DocPayload): boolean {
  if (doc.pdf) return true;
  if (doc.doc_type !== "file") return false;
  const mime = (doc.file?.mime_type ?? "").toLowerCase();
  if (mime === "application/pdf") return true;
  return (doc.file?.filename ?? "").toLowerCase().endsWith(".pdf");
}

function extractNodePlainText(node: Record<string, unknown>): string {
  if (typeof node.text === "string") return node.text;
  const content = node.content;
  if (!Array.isArray(content)) return "";
  return content
    .map((child) =>
      child && typeof child === "object"
        ? extractNodePlainText(child as Record<string, unknown>)
        : "",
    )
    .join("");
}

function bodyStartsWithTitleHeading(
  body: Record<string, unknown> | undefined,
  title: string | undefined,
): boolean {
  const normalizedTitle = (title ?? "").trim().toLowerCase();
  if (!normalizedTitle || !body || !Array.isArray(body.content)) return false;
  const first = body.content[0];
  if (!first || typeof first !== "object") return false;
  const node = first as Record<string, unknown>;
  if (node.type !== "heading") return false;
  const attrs = node.attrs as Record<string, unknown> | undefined;
  const level = Number(attrs?.level ?? 0);
  if (level !== 1) return false;
  const headingText = extractNodePlainText(node).trim().toLowerCase();
  return headingText !== "" && headingText === normalizedTitle;
}

function LinksSection({
  title,
  links,
  onSelect,
}: {
  title: string;
  links: readonly DocLink[] | undefined;
  onSelect?: () => void;
}) {
  if (!links || links.length === 0) return null;
  return (
    <div className="guta-links-group">
      <h3>{title}</h3>
      <ul>
        {links.map((link, idx) => (
          <li key={`${link.node_id}-${link.block_id ?? ""}-${idx}`}>
            <a href={buildDocRoute(link.node_id, link.block_id)} onClick={onSelect}>
              {link.title || link.node_id}
            </a>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function App() {
  const [site, setSite] = useState<SiteData | null>(null);
  const [siteError, setSiteError] = useState("");
  const [route, setRoute] = useState<SiteRoute>(() =>
    parseHashRoute(typeof window !== "undefined" ? window.location.hash : ""),
  );
  const [themeMode, setThemeMode] = useState<SiteThemeMode>("system");
  const [prefersDark, setPrefersDark] = useState<boolean>(() => {
    try {
      return window.matchMedia?.("(prefers-color-scheme: dark)").matches ?? false;
    } catch {
      return false;
    }
  });
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [infoOpen, setInfoOpen] = useState(false);
  const [lightboxState, setLightboxState] = useState<LightboxState | null>(null);

  const handleOpenLightbox = useCallback(
    (item: LightboxItem, items?: LightboxItem[], index?: number) => {
      const list = items && items.length > 0 ? items : [item];
      const safeIndex =
        typeof index === "number" && index >= 0 && index < list.length ? index : 0;
      setLightboxState({ items: list, index: safeIndex });
    },
    [],
  );

  const handleLightboxIndexChange = useCallback((index: number) => {
    setLightboxState((prev) => {
      if (!prev || prev.items.length === 0) return prev;
      const safeIndex = Math.min(prev.items.length - 1, Math.max(0, index));
      if (safeIndex === prev.index) return prev;
      return { ...prev, index: safeIndex };
    });
  }, []);

  const [doc, setDoc] = useState<DocPayload | null>(null);
  const [docLoading, setDocLoading] = useState(false);
  const [docError, setDocError] = useState("");
  const [activeTocId, setActiveTocId] = useState<string | null>(null);
  const mainRef = useRef<HTMLElement | null>(null);
  const searchClient = useMemo(() => createSearchClient(), []);

  const loadSite = useCallback((force = false) => {
    setSiteError("");
    void loadSiteData(force)
      .then((data) => {
        setSite(data);
        setThemeMode(loadStoredThemeMode(data.themes?.mode));
        document.title = data.title || "谷塔站点";
      })
      .catch((err) => {
        setSiteError(err instanceof Error ? err.message : String(err));
      });
  }, []);

  useEffect(() => {
    loadSite(false);
  }, [loadSite]);

  useEffect(() => {
    const onHashChange = () => setRoute(parseHashRoute(window.location.hash));
    window.addEventListener("hashchange", onHashChange);
    return () => window.removeEventListener("hashchange", onHashChange);
  }, []);

  useEffect(() => {
    const mql = window.matchMedia?.("(prefers-color-scheme: dark)");
    if (!mql) return;
    const onChange = (event: MediaQueryListEvent) => setPrefersDark(event.matches);
    mql.addEventListener?.("change", onChange);
    return () => mql.removeEventListener?.("change", onChange);
  }, []);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setSearchOpen((prev) => !prev);
      } else if (event.key === "Escape" && infoOpen && !lightboxState) {
        setInfoOpen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [infoOpen, lightboxState]);

  const texts = useMemo(() => getSiteTexts(site?.locale), [site?.locale]);
  const effectiveTheme = useMemo(
    () => resolveSiteTheme(site?.themes, themeMode, prefersDark),
    [site?.themes, themeMode, prefersDark],
  );

  useEffect(() => {
    applySiteTheme(effectiveTheme);
  }, [effectiveTheme]);

  const handleToggleTheme = () => {
    setThemeMode((prev) => {
      const next = cycleThemeMode(prev);
      saveStoredThemeMode(next);
      return next;
    });
  };

  const handleToggleSidebar = () => {
    if (window.matchMedia?.("(max-width: 760px)").matches) {
      setDrawerOpen((prev) => !prev);
    } else {
      setSidebarCollapsed((prev) => !prev);
    }
  };

  const activeDocId = useMemo(() => {
    if (route.kind === "doc") return route.nodeId;
    if (route.kind === "home" && site && !site.home_is_overview && site.home_node_id) {
      return site.home_node_id;
    }
    return null;
  }, [route, site]);

  const activeBlockId = route.kind === "doc" ? route.blockId : undefined;
  const activeBlockIdRef = useRef(activeBlockId);
  activeBlockIdRef.current = activeBlockId;

  useEffect(() => {
    setInfoOpen(false);
    setLightboxState(null);
    if (!activeDocId) {
      setDoc(null);
      setDocError("");
      setDocLoading(false);
      return;
    }
    let cancelled = false;
    setDocLoading(true);
    setDocError("");
    void loadDocPayload(activeDocId)
      .then((payload) => {
        if (!cancelled) {
          setDoc(payload);
          setDocLoading(false);
          if (!activeBlockIdRef.current && mainRef.current) {
            mainRef.current.scrollTop = 0;
          }
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setDoc(null);
          setDocError(err instanceof Error ? err.message : String(err));
          setDocLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [activeDocId]);

  const isPdf = Boolean(doc && isPdfDoc(doc));
  const isDrawing = Boolean(doc && doc.doc_type === "drawing");
  const isFullBleed = Boolean(activeDocId && doc && !docLoading && !docError && (isPdf || isDrawing));

  const tocItems = useMemo(() => {
    if (!doc || (doc.doc_type !== "kdoc" && doc.doc_type !== "markdown")) return [];
    return extractDocumentTocFromJson(doc.body);
  }, [doc]);

  const hasToc = Boolean(activeDocId && doc && !docLoading && !docError && !isFullBleed && tocItems.length > 0);

  useEffect(() => {
    setActiveTocId(tocItems[0]?.id ?? null);
    if (tocItems.length === 0) return;

    const updateActive = () => {
      const scroller = mainRef.current;
      const viewportTop = scroller ? scroller.getBoundingClientRect().top : 0;
      const entries: Array<{ id: string; top: number }> = [];
      for (const item of tocItems) {
        if (!item.blockId) continue;
        const el = document.querySelector(
          `[data-block-id="${CSS.escape(item.blockId)}"]`,
        ) as HTMLElement | null;
        if (el) {
          entries.push({ id: item.id, top: el.getBoundingClientRect().top });
        }
      }
      if (entries.length > 0) {
        setActiveTocId(activeTocIdByScroll(entries, viewportTop, 96));
      }
    };

    const scroller = mainRef.current;
    scroller?.addEventListener("scroll", updateActive, { passive: true });
    window.addEventListener("scroll", updateActive, { passive: true });
    updateActive();
    return () => {
      scroller?.removeEventListener("scroll", updateActive);
      window.removeEventListener("scroll", updateActive);
    };
  }, [tocItems]);

  const nodeMap = useMemo(() => (site ? flattenSiteNodes(site.tree) : new Map()), [site]);
  const defaultExpanded = useMemo(() => {
    if (!site) return new Set<string>();
    const targetId =
      route.kind === "doc" || route.kind === "folder" ? route.nodeId : site.home_node_id ?? "";
    if (!targetId) return new Set<string>();
    return new Set(collectAncestorIds(site.tree, targetId));
  }, [site, route]);

  const navigate = useCallback((href: string) => {
    window.location.hash = href;
    setDrawerOpen(false);
    setInfoOpen(false);
  }, []);

  if (siteError) {
    return (
      <div className="guta-site-center">
        <h1>{texts.siteLoadError}</h1>
        <p>{siteError}</p>
        <button
          type="button"
          className="guta-site-btn guta-site-btn-primary"
          onClick={() => loadSite(true)}
        >
          {texts.retry}
        </button>
      </div>
    );
  }

  if (!site) {
    return <div className="guta-site-center">{texts.loading}</div>;
  }

  const themeLabel =
    themeMode === "light"
      ? texts.themeLight
      : themeMode === "dark"
        ? texts.themeDark
        : texts.themeSystem;
  const themeIcon =
    themeMode === "light" ? (
      <IconSun size={15} />
    ) : themeMode === "dark" ? (
      <IconMoon size={15} />
    ) : (
      <IconMonitor size={15} />
    );

  const renderDocNavBar = () => {
    if (route.kind === "folder") {
      const folder = findSiteNode(site.tree, route.nodeId);
      return (
        <div className="guta-doc-navbar">
          <nav className="guta-breadcrumbs" aria-label="Breadcrumb">
            <a href={buildHomeRoute()}>{site.title}</a>
            <span className="guta-crumb-sep">/</span>
            <span className="guta-crumb-current">{folder?.title || route.nodeId}</span>
          </nav>
        </div>
      );
    }

    if (route.kind === "tag") {
      const tagEntry = site.tags.find((t) => t.tag === route.tag || t.display === route.tag);
      return (
        <div className="guta-doc-navbar">
          <nav className="guta-breadcrumbs" aria-label="Breadcrumb">
            <a href={buildHomeRoute()}>{site.title}</a>
            <span className="guta-crumb-sep">/</span>
            <span className="guta-crumb-current">#{tagEntry?.display || route.tag}</span>
          </nav>
        </div>
      );
    }

    if (!activeDocId || !doc || docLoading || docError) {
      return null;
    }

    const pdf = doc.pdf;
    const pdfDownloadUrl = isPdf && pdf && !pdf.missing && pdf.url ? pdf.url : "";
    const drawingEntry = isDrawing
      ? doc.drawings?.["preview"] ?? Object.values(doc.drawings ?? {})[0]
      : undefined;
    const drawingDownloadUrl =
      drawingEntry && !drawingEntry.missing
        ? drawingEntry.svg_url || drawingEntry.png_url || ""
        : "";
    const fileDownloadUrl =
      !isPdf && !isDrawing && doc.file && !doc.file.missing && doc.file.url ? doc.file.url : "";

    const hasLinks = Boolean(doc.outlinks?.length || doc.backlinks?.length);
    const hasInfo = Boolean(
      hasLinks || doc.children?.length || doc.tags?.length || doc.updated_at || pdf?.byte_size,
    );

    const crumbs = doc.breadcrumbs ?? [];

    return (
      <div className="guta-doc-navbar">
        <nav className="guta-breadcrumbs" aria-label="Breadcrumb">
          {crumbs.length > 0 ? (
            crumbs.map((crumb, idx) => {
              const isLast = idx === crumbs.length - 1;
              return (
                <span key={crumb.id} className="guta-crumb-wrap">
                  {idx > 0 && <span className="guta-crumb-sep">/</span>}
                  {isLast ? (
                    <span className="guta-crumb-current" title={crumb.title || crumb.id}>
                      {crumb.title || crumb.id}
                    </span>
                  ) : (
                    <a
                      href={
                        crumb.kind === "folder"
                          ? buildFolderRoute(crumb.id)
                          : buildDocRoute(crumb.id)
                      }
                      title={crumb.title || crumb.id}
                    >
                      {crumb.title || crumb.id}
                    </a>
                  )}
                </span>
              );
            })
          ) : (
            <span className="guta-crumb-current" title={doc.title || doc.id}>
              {doc.title || doc.id}
            </span>
          )}
        </nav>

        <div className="guta-doc-navbar-actions">
          {pdfDownloadUrl && (
            <a
              className="guta-icon-btn"
              href={pdfDownloadUrl}
              download={pdf?.filename || true}
              title={
                pdf?.filename
                  ? `${texts.downloadPdf} · ${pdf.filename}${pdf.byte_size ? ` (${formatBytes(pdf.byte_size)})` : ""}`
                  : texts.downloadPdf
              }
              aria-label={texts.downloadPdf}
            >
              <IconDownload size={14} />
            </a>
          )}
          {drawingDownloadUrl && (
            <a
              className="guta-icon-btn"
              href={drawingDownloadUrl}
              download
              title={texts.download}
              aria-label={texts.download}
            >
              <IconDownload size={14} />
            </a>
          )}
          {fileDownloadUrl && (
            <a
              className="guta-icon-btn"
              href={fileDownloadUrl}
              download={doc.file?.filename || true}
              title={texts.download}
              aria-label={texts.download}
            >
              <IconDownload size={14} />
            </a>
          )}
          {(isFullBleed ? hasInfo : hasLinks) && (
            <button
              type="button"
              className={`guta-icon-btn${infoOpen ? " is-active" : ""}`}
              onClick={() => setInfoOpen((prev) => !prev)}
              title={isFullBleed ? texts.docInfoTitle : texts.backlinksTitle}
              aria-label={isFullBleed ? texts.docInfoTitle : texts.backlinksTitle}
              aria-pressed={infoOpen}
            >
              {isFullBleed ? <IconInfo size={14} /> : <IconLink size={14} />}
            </button>
          )}
        </div>
      </div>
    );
  };

  const renderMain = () => {
    if (route.kind === "folder") {
      const folder = findSiteNode(site.tree, route.nodeId);
      const children = folder?.children ?? [];
      return (
        <article className="guta-article">
          <h1 className="guta-article-title">{folder?.title || route.nodeId}</h1>
          {children.length === 0 ? (
            <div className="guta-site-placeholder">{texts.folderEmpty}</div>
          ) : (
            <div className="guta-card-grid">
              {children.map((child) => {
                const href =
                  child.is_folder && !child.is_page_as_folder
                    ? buildFolderRoute(child.id)
                    : buildDocRoute(child.id);
                return (
                  <a key={child.id} href={href} className="guta-child-card">
                    <div className="guta-child-card-title">
                      <span className="guta-child-card-icon" aria-hidden="true">
                        <NodeTypeIcon node={child} size={14} />
                      </span>
                      <span>{child.title || child.id}</span>
                    </div>
                    <div className="guta-child-card-meta">
                      {child.is_folder && !child.is_page_as_folder
                        ? texts.overviewFolders
                        : child.doc_type || "document"}
                    </div>
                  </a>
                );
              })}
            </div>
          )}
        </article>
      );
    }

    if (route.kind === "tag") {
      const tagEntry = site.tags.find((t) => t.tag === route.tag || t.display === route.tag);
      const matchedNodes = (tagEntry?.node_ids ?? [])
        .map((id) => nodeMap.get(id))
        .filter((n): n is NonNullable<typeof n> => Boolean(n));
      return (
        <article className="guta-article">
          <h1 className="guta-article-title">
            {texts.tagPrefix}: #{tagEntry?.display || route.tag}
          </h1>
          {matchedNodes.length === 0 ? (
            <div className="guta-site-placeholder">{texts.tagEmpty}</div>
          ) : (
            <div className="guta-card-grid">
              {matchedNodes.map((node) => {
                const href =
                  node.is_folder && !node.is_page_as_folder
                    ? buildFolderRoute(node.id)
                    : buildDocRoute(node.id);
                return (
                  <a key={node.id} href={href} className="guta-child-card">
                    <div className="guta-child-card-title">
                      <span className="guta-child-card-icon" aria-hidden="true">
                        <NodeTypeIcon node={node} size={14} />
                      </span>
                      <span>{node.title || node.id}</span>
                    </div>
                    <div className="guta-child-card-meta">
                      {formatDate(node.updated_at, texts.locale)}
                    </div>
                  </a>
                );
              })}
            </div>
          )}
        </article>
      );
    }

    if (route.kind === "home" && (site.home_is_overview || !site.home_node_id)) {
      const isEmpty = site.stats.doc_count === 0 && site.tree.length === 0;
      return (
        <article className="guta-article guta-overview">
          <h1 className="guta-article-title">{site.title}</h1>
          {site.subtitle && <p className="guta-overview-sub">{site.subtitle}</p>}
          {isEmpty ? (
            <div className="guta-site-placeholder">
              <strong>{texts.emptySiteTitle}</strong>
              <p>{texts.emptySiteBody}</p>
            </div>
          ) : (
            <>
              <div className="guta-stats-grid">
                <div className="guta-stat-card">
                  <span className="guta-stat-val">{site.stats.doc_count}</span>
                  <span className="guta-stat-label">{texts.overviewDocs}</span>
                </div>
                <div className="guta-stat-card">
                  <span className="guta-stat-val">{site.stats.folder_count}</span>
                  <span className="guta-stat-label">{texts.overviewFolders}</span>
                </div>
                <div className="guta-stat-card">
                  <span className="guta-stat-val">{site.stats.tag_count}</span>
                  <span className="guta-stat-label">{texts.overviewTags}</span>
                </div>
                <div className="guta-stat-card">
                  <span className="guta-stat-val">{site.stats.object_count}</span>
                  <span className="guta-stat-label">{texts.overviewObjects}</span>
                </div>
              </div>
              {site.tree.length > 0 && (
                <section className="guta-children-section">
                  <h2>{texts.childrenTitle}</h2>
                  <div className="guta-card-grid">
                    {site.tree.map((node) => {
                      const href =
                        node.is_folder && !node.is_page_as_folder
                          ? buildFolderRoute(node.id)
                          : buildDocRoute(node.id);
                      return (
                        <a key={node.id} href={href} className="guta-child-card">
                          <div className="guta-child-card-title">
                            <span className="guta-child-card-icon" aria-hidden="true">
                              <NodeTypeIcon node={node} size={14} />
                            </span>
                            <span>{node.title || node.id}</span>
                          </div>
                          <div className="guta-child-card-meta">
                            {formatDate(node.updated_at, texts.locale)}
                          </div>
                        </a>
                      );
                    })}
                  </div>
                </section>
              )}
            </>
          )}
        </article>
      );
    }

    if (docLoading) {
      return (
        <div className="guta-site-center-inline">
          <div className="guta-site-placeholder">{texts.loading}</div>
        </div>
      );
    }

    if (docError || !doc) {
      return (
        <div className="guta-site-center-inline">
          <div className="guta-site-placeholder guta-site-error" role="alert">
            {texts.docLoadError}: {docError || activeDocId}
          </div>
        </div>
      );
    }

    if (isFullBleed) {
      return (
        <div className="guta-full-bleed-view">
          {doc.degraded && doc.degraded_reason && (
            <div className="guta-site-status-banner" role="status">
              {texts.degradedPrefix}
              {doc.degraded_reason}
            </div>
          )}
          {doc.missing_objects && doc.missing_objects.length > 0 && (
            <div className="guta-site-status-banner" role="status">
              <strong>{texts.missingObjectTitle}</strong>: {texts.missingObjectBody}
            </div>
          )}
          {isPdf ? (
            <PdfView doc={doc} theme={effectiveTheme} texts={texts} />
          ) : (
            <DrawingView doc={doc} texts={texts} />
          )}
        </div>
      );
    }

    const isRichDoc = doc.doc_type === "kdoc" || doc.doc_type === "markdown";
    const hideDuplicateTitle = isRichDoc && bodyStartsWithTitleHeading(doc.body, doc.title);
    const hasMetaRow = Boolean(doc.updated_at || (doc.tags && doc.tags.length > 0));

    const renderBody = () => {
      if (isRichDoc) {
        return (
          <KdocView
            doc={doc}
            texts={texts}
            activeBlockId={activeBlockId}
            onOpenLightbox={handleOpenLightbox}
          />
        );
      }
      return <FileView doc={doc} texts={texts} onOpenLightbox={handleOpenLightbox} />;
    };

    return (
      <article className="guta-article">
        {(!hideDuplicateTitle || hasMetaRow) && (
          <header className={`guta-article-head${hideDuplicateTitle ? " is-compact" : ""}`}>
            {!hideDuplicateTitle && (
              <h1 className="guta-article-title">{doc.title || doc.id}</h1>
            )}
            {hasMetaRow && (
              <div className="guta-article-meta">
                {doc.updated_at && (
                  <span>
                    {texts.updatedAt} {formatDate(doc.updated_at, texts.locale)}
                  </span>
                )}
                {doc.tags && doc.tags.length > 0 && (
                  <div className="guta-article-tags">
                    {doc.tags.map((tag) => (
                      <a key={tag} href={buildTagRoute(tag)} className="guta-tag-pill">
                        #{tag}
                      </a>
                    ))}
                  </div>
                )}
              </div>
            )}
          </header>
        )}

        {doc.degraded && doc.degraded_reason && (
          <div className="guta-site-notice" role="status">
            {texts.degradedPrefix}
            {doc.degraded_reason}
          </div>
        )}

        {doc.missing_objects && doc.missing_objects.length > 0 && (
          <div className="guta-site-notice" role="status">
            <strong>{texts.missingObjectTitle}</strong>: {texts.missingObjectBody}
          </div>
        )}

        <div className="guta-article-body">{renderBody()}</div>

        {doc.children && doc.children.length > 0 && (
          <section className="guta-children-section">
            <h2>{texts.childrenTitle}</h2>
            <div className="guta-card-grid">
              {doc.children.map((child) => (
                <a
                  key={child.id}
                  href={
                    child.kind === "folder"
                      ? buildFolderRoute(child.id)
                      : buildDocRoute(child.id)
                  }
                  className="guta-child-card"
                >
                  <div className="guta-child-card-title">
                    <span className="guta-child-card-icon" aria-hidden="true">
                      <NodeTypeIcon
                        node={{
                          kind: child.kind,
                          doc_type: child.doc_type,
                          is_folder: child.kind === "folder",
                          is_page_as_folder: false,
                        }}
                        size={14}
                      />
                    </span>
                    <span>{child.title || child.id}</span>
                  </div>
                  <div className="guta-child-card-meta">
                    {formatDate(child.updated_at, texts.locale)}
                  </div>
                </a>
              ))}
            </div>
          </section>
        )}

        {(doc.outlinks?.length || doc.backlinks?.length) ? (
          <footer className="guta-links-panel-inline">
            <LinksSection title={texts.outlinksTitle} links={doc.outlinks} />
            <LinksSection title={texts.backlinksTitle} links={doc.backlinks} />
          </footer>
        ) : null}
      </article>
    );
  };

  return (
    <div className={`guta-site-shell${sidebarCollapsed ? " is-sidebar-collapsed" : ""}`}>
      <aside className={`guta-site-sidebar${drawerOpen ? " is-open" : ""}`}>
        <div className="guta-sidebar-header">
          <a
            href={buildHomeRoute()}
            className="guta-sidebar-brand"
            title={site.title}
            onClick={() => setDrawerOpen(false)}
          >
            <span className="guta-sidebar-brand-icon" aria-hidden="true">
              <img src="./logo-mark.png" alt="" width={16} height={16} draggable={false} />
            </span>
            <span className="guta-sidebar-brand-text">{site.title}</span>
          </a>
        </div>
        <div className="guta-sidebar-scroll">
          <NavTree
            tree={site.tree}
            tags={site.tags}
            route={route}
            texts={texts}
            defaultExpanded={defaultExpanded}
            onNavigate={() => setDrawerOpen(false)}
          />
        </div>
      </aside>
      {drawerOpen && (
        <div className="guta-drawer-backdrop" onClick={() => setDrawerOpen(false)} />
      )}

      <div className="guta-site-workspace">
        <header className="guta-site-header">
          <div className="guta-header-left">
            <button
              type="button"
              className={`guta-icon-btn${!sidebarCollapsed ? " is-active-subtle" : ""}`}
              onClick={handleToggleSidebar}
              title={texts.toggleSidebar}
              aria-label={texts.toggleSidebar}
            >
              <IconPanelLeft size={15} />
            </button>
            <a href={buildHomeRoute()} className="guta-header-brand">
              <img
                className="guta-header-brand-mark"
                src="./logo-mark.png"
                alt=""
                width={16}
                height={16}
                draggable={false}
              />
              <span>{site.title}</span>
            </a>
          </div>
          <div className="guta-header-right">
            <button
              type="button"
              className="guta-search-trigger"
              onClick={() => setSearchOpen(true)}
            >
              <IconSearch size={13} />
              <span className="guta-search-trigger-label">{texts.searchButton}</span>
              <kbd>⌘K</kbd>
            </button>
            <button
              type="button"
              className="guta-icon-btn"
              onClick={handleToggleTheme}
              title={themeLabel}
              aria-label={themeLabel}
            >
              {themeIcon}
            </button>
          </div>
        </header>

        {renderDocNavBar()}

        <div className="guta-site-workspace-body">
          <main
            ref={mainRef}
            className={`guta-site-main${isFullBleed ? " is-full-bleed" : ""}`}
          >
            {renderMain()}
          </main>

          {hasToc && (
            <aside className="guta-site-toc" aria-label={texts.tocTitle}>
              <div className="guta-toc-inner">
                <div className="guta-nav-heading">{texts.tocTitle}</div>
                <ul>
                  {tocItems.map((item) => (
                    <li key={item.id} style={{ paddingLeft: item.depth * 12 }}>
                      <a
                        href={
                          activeDocId && item.blockId
                            ? buildDocRoute(activeDocId, item.blockId)
                            : buildHomeRoute()
                        }
                        className={`guta-toc-link${activeTocId === item.id ? " is-active" : ""}`}
                      >
                        {item.number ? `${item.number} ` : ""}
                        {item.text}
                      </a>
                    </li>
                  ))}
                </ul>
              </div>
            </aside>
          )}

          {infoOpen && doc && (
            <aside
              className="guta-info-drawer"
              aria-label={isFullBleed ? texts.docInfoTitle : texts.backlinksTitle}
            >
              <div className="guta-info-drawer-head">
                <span>{isFullBleed ? texts.docInfoTitle : texts.backlinksTitle}</span>
                <button
                  type="button"
                  className="guta-icon-btn"
                  onClick={() => setInfoOpen(false)}
                  aria-label={texts.lightboxClose}
                >
                  <IconClose size={14} />
                </button>
              </div>
              <div className="guta-info-drawer-body">
                {isFullBleed && (
                  <div className="guta-info-meta">
                    <div className="guta-info-title">{doc.title || doc.id}</div>
                    {doc.pdf?.filename && (
                      <div className="guta-info-row">
                        <span>{doc.pdf.filename}</span>
                        {doc.pdf.byte_size ? <span>{formatBytes(doc.pdf.byte_size)}</span> : null}
                      </div>
                    )}
                    {doc.updated_at && (
                      <div className="guta-info-row">
                        <span>
                          {texts.updatedAt} {formatDate(doc.updated_at, texts.locale)}
                        </span>
                      </div>
                    )}
                    {doc.tags && doc.tags.length > 0 && (
                      <div className="guta-article-tags">
                        {doc.tags.map((tag) => (
                          <a
                            key={tag}
                            href={buildTagRoute(tag)}
                            className="guta-tag-pill"
                            onClick={() => setInfoOpen(false)}
                          >
                            #{tag}
                          </a>
                        ))}
                      </div>
                    )}
                  </div>
                )}
                {doc.children && doc.children.length > 0 && (
                  <div className="guta-links-group">
                    <h3>{texts.childrenTitle}</h3>
                    <ul>
                      {doc.children.map((child) => (
                        <li key={child.id}>
                          <a
                            href={
                              child.kind === "folder"
                                ? buildFolderRoute(child.id)
                                : buildDocRoute(child.id)
                            }
                            onClick={() => setInfoOpen(false)}
                          >
                            {child.title || child.id}
                          </a>
                        </li>
                      ))}
                    </ul>
                  </div>
                )}
                <LinksSection
                  title={texts.outlinksTitle}
                  links={doc.outlinks}
                  onSelect={() => setInfoOpen(false)}
                />
                <LinksSection
                  title={texts.backlinksTitle}
                  links={doc.backlinks}
                  onSelect={() => setInfoOpen(false)}
                />
              </div>
            </aside>
          )}
        </div>
      </div>

      <SearchModal
        open={searchOpen}
        client={searchClient}
        texts={texts}
        onClose={() => setSearchOpen(false)}
        onSelect={navigate}
      />
      <Lightbox
        state={lightboxState}
        texts={texts}
        onIndexChange={handleLightboxIndexChange}
        onClose={() => setLightboxState(null)}
      />
    </div>
  );
}
