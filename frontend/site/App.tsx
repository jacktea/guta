import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { DrawingView } from "./components/DrawingView.tsx";
import { FileView } from "./components/FileView.tsx";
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
import { formatDate, getSiteTexts } from "./i18n.ts";
import type { LightboxItem } from "./kdocAdapter.ts";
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

function LinksSection({
  title,
  links,
}: {
  title: string;
  links: readonly DocLink[] | undefined;
}) {
  if (!links || links.length === 0) return null;
  return (
    <div className="gota-links-group">
      <h3>{title}</h3>
      <ul>
        {links.map((link, idx) => (
          <li key={`${link.node_id}-${link.block_id ?? ""}-${idx}`}>
            <a href={buildDocRoute(link.node_id, link.block_id)}>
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
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [lightboxItem, setLightboxItem] = useState<LightboxItem | null>(null);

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
        document.title = data.title || "Gota Site";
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
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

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

  const tocItems = useMemo(() => {
    if (!doc || (doc.doc_type !== "kdoc" && doc.doc_type !== "markdown")) return [];
    return extractDocumentTocFromJson(doc.body);
  }, [doc]);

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
  }, []);

  if (siteError) {
    return (
      <div className="gota-site-center">
        <h1>{texts.siteLoadError}</h1>
        <p>{siteError}</p>
        <button type="button" className="gota-site-btn gota-site-btn-primary" onClick={() => loadSite(true)}>
          {texts.retry}
        </button>
      </div>
    );
  }

  if (!site) {
    return <div className="gota-site-center">{texts.loading}</div>;
  }

  const themeLabel =
    themeMode === "light"
      ? texts.themeLight
      : themeMode === "dark"
        ? texts.themeDark
        : texts.themeSystem;
  const themeIcon = themeMode === "light" ? "☀" : themeMode === "dark" ? "☾" : "◐";

  const renderMain = () => {
    if (route.kind === "folder") {
      const folder = findSiteNode(site.tree, route.nodeId);
      const children = folder?.children ?? [];
      return (
        <article className="gota-article">
          <h1 className="gota-article-title">{folder?.title || route.nodeId}</h1>
          {children.length === 0 ? (
            <div className="gota-site-placeholder">{texts.folderEmpty}</div>
          ) : (
            <div className="gota-card-grid">
              {children.map((child) => {
                const href =
                  child.is_folder && !child.is_page_as_folder
                    ? buildFolderRoute(child.id)
                    : buildDocRoute(child.id);
                return (
                  <a key={child.id} href={href} className="gota-child-card">
                    <div className="gota-child-card-title">{child.title || child.id}</div>
                    <div className="gota-child-card-meta">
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
        <article className="gota-article">
          <h1 className="gota-article-title">
            {texts.tagPrefix}: #{tagEntry?.display || route.tag}
          </h1>
          {matchedNodes.length === 0 ? (
            <div className="gota-site-placeholder">{texts.tagEmpty}</div>
          ) : (
            <div className="gota-card-grid">
              {matchedNodes.map((node) => {
                const href =
                  node.is_folder && !node.is_page_as_folder
                    ? buildFolderRoute(node.id)
                    : buildDocRoute(node.id);
                return (
                  <a key={node.id} href={href} className="gota-child-card">
                    <div className="gota-child-card-title">{node.title || node.id}</div>
                    <div className="gota-child-card-meta">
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
        <article className="gota-article gota-overview">
          <h1 className="gota-article-title">{site.title}</h1>
          {site.subtitle && <p className="gota-overview-sub">{site.subtitle}</p>}
          {isEmpty ? (
            <div className="gota-site-placeholder">
              <strong>{texts.emptySiteTitle}</strong>
              <p>{texts.emptySiteBody}</p>
            </div>
          ) : (
            <>
              <div className="gota-stats-grid">
                <div className="gota-stat-card">
                  <span className="gota-stat-val">{site.stats.doc_count}</span>
                  <span className="gota-stat-label">{texts.overviewDocs}</span>
                </div>
                <div className="gota-stat-card">
                  <span className="gota-stat-val">{site.stats.folder_count}</span>
                  <span className="gota-stat-label">{texts.overviewFolders}</span>
                </div>
                <div className="gota-stat-card">
                  <span className="gota-stat-val">{site.stats.tag_count}</span>
                  <span className="gota-stat-label">{texts.overviewTags}</span>
                </div>
                <div className="gota-stat-card">
                  <span className="gota-stat-val">{site.stats.object_count}</span>
                  <span className="gota-stat-label">{texts.overviewObjects}</span>
                </div>
              </div>
              {site.tree.length > 0 && (
                <section className="gota-children-section">
                  <h2>{texts.childrenTitle}</h2>
                  <div className="gota-card-grid">
                    {site.tree.map((node) => {
                      const href =
                        node.is_folder && !node.is_page_as_folder
                          ? buildFolderRoute(node.id)
                          : buildDocRoute(node.id);
                      return (
                        <a key={node.id} href={href} className="gota-child-card">
                          <div className="gota-child-card-title">{node.title || node.id}</div>
                          <div className="gota-child-card-meta">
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
      return <div className="gota-site-placeholder">{texts.loading}</div>;
    }

    if (docError || !doc) {
      return (
        <div className="gota-site-placeholder gota-site-error" role="alert">
          {texts.docLoadError}: {docError || activeDocId}
        </div>
      );
    }

    const renderBody = () => {
      if (doc.doc_type === "kdoc" || doc.doc_type === "markdown") {
        return (
          <KdocView
            doc={doc}
            texts={texts}
            activeBlockId={activeBlockId}
            onOpenLightbox={setLightboxItem}
          />
        );
      }
      if (doc.doc_type === "drawing") {
        return <DrawingView doc={doc} texts={texts} />;
      }
      if (isPdfDoc(doc)) {
        return <PdfView doc={doc} theme={effectiveTheme} texts={texts} />;
      }
      return <FileView doc={doc} texts={texts} onOpenLightbox={setLightboxItem} />;
    };

    return (
      <article className="gota-article">
        {doc.breadcrumbs && doc.breadcrumbs.length > 0 && (
          <nav className="gota-breadcrumbs" aria-label="Breadcrumb">
            <a href={buildHomeRoute()}>{texts.homeLabel}</a>
            {doc.breadcrumbs.map((crumb) => (
              <span key={crumb.id} className="gota-crumb-wrap">
                <span className="gota-crumb-sep">/</span>
                <a
                  href={
                    crumb.kind === "folder"
                      ? buildFolderRoute(crumb.id)
                      : buildDocRoute(crumb.id)
                  }
                >
                  {crumb.title || crumb.id}
                </a>
              </span>
            ))}
          </nav>
        )}

        <header className="gota-article-head">
          <h1 className="gota-article-title">{doc.title || doc.id}</h1>
          <div className="gota-article-meta">
            {doc.updated_at && (
              <span>
                {texts.updatedAt} {formatDate(doc.updated_at, texts.locale)}
              </span>
            )}
            {doc.tags && doc.tags.length > 0 && (
              <div className="gota-article-tags">
                {doc.tags.map((tag) => (
                  <a key={tag} href={buildTagRoute(tag)} className="gota-tag-pill">
                    #{tag}
                  </a>
                ))}
              </div>
            )}
          </div>
        </header>

        {doc.degraded && doc.degraded_reason && (
          <div className="gota-site-notice" role="status">
            {texts.degradedPrefix}
            {doc.degraded_reason}
          </div>
        )}

        {doc.missing_objects && doc.missing_objects.length > 0 && (
          <div className="gota-site-notice" role="status">
            <strong>{texts.missingObjectTitle}</strong>: {texts.missingObjectBody}
          </div>
        )}

        <div className="gota-article-body">{renderBody()}</div>

        {doc.children && doc.children.length > 0 && (
          <section className="gota-children-section">
            <h2>{texts.childrenTitle}</h2>
            <div className="gota-card-grid">
              {doc.children.map((child) => (
                <a
                  key={child.id}
                  href={
                    child.kind === "folder"
                      ? buildFolderRoute(child.id)
                      : buildDocRoute(child.id)
                  }
                  className="gota-child-card"
                >
                  <div className="gota-child-card-title">{child.title || child.id}</div>
                  <div className="gota-child-card-meta">
                    {formatDate(child.updated_at, texts.locale)}
                  </div>
                </a>
              ))}
            </div>
          </section>
        )}

        {(doc.outlinks?.length || doc.backlinks?.length) ? (
          <footer className="gota-links-panel">
            <LinksSection title={texts.outlinksTitle} links={doc.outlinks} />
            <LinksSection title={texts.backlinksTitle} links={doc.backlinks} />
          </footer>
        ) : null}
      </article>
    );
  };

  return (
    <div className="gota-site-shell">
      <header className="gota-site-header">
        <div className="gota-header-left">
          <button
            type="button"
            className="gota-site-btn gota-menu-btn"
            onClick={() => setDrawerOpen((prev) => !prev)}
            aria-label={texts.menuToggle}
          >
            ☰
          </button>
          <a href={buildHomeRoute()} className="gota-site-brand">
            {site.title}
          </a>
        </div>
        <div className="gota-header-right">
          <button
            type="button"
            className="gota-search-trigger"
            onClick={() => setSearchOpen(true)}
          >
            <span>{texts.searchButton}</span>
            <kbd>⌘K</kbd>
          </button>
          <button
            type="button"
            className="gota-site-btn"
            onClick={handleToggleTheme}
            title={themeLabel}
            aria-label={themeLabel}
          >
            {themeIcon}
          </button>
        </div>
      </header>

      <div className="gota-site-layout">
        <aside className={`gota-site-sidebar${drawerOpen ? " is-open" : ""}`}>
          <NavTree
            tree={site.tree}
            tags={site.tags}
            route={route}
            texts={texts}
            defaultExpanded={defaultExpanded}
            onNavigate={() => setDrawerOpen(false)}
          />
        </aside>
        {drawerOpen && (
          <div className="gota-drawer-backdrop" onClick={() => setDrawerOpen(false)} />
        )}

        <main ref={mainRef} className="gota-site-main">
          {renderMain()}
        </main>

        <aside className="gota-site-toc" aria-label={texts.tocTitle}>
          {tocItems.length > 0 && (
            <div className="gota-toc-inner">
              <div className="gota-nav-heading">{texts.tocTitle}</div>
              <ul>
                {tocItems.map((item) => (
                  <li key={item.id} style={{ paddingLeft: item.depth * 12 }}>
                    <a
                      href={
                        activeDocId && item.blockId
                          ? buildDocRoute(activeDocId, item.blockId)
                          : buildHomeRoute()
                      }
                      className={`gota-toc-link${activeTocId === item.id ? " is-active" : ""}`}
                    >
                      {item.number ? `${item.number} ` : ""}
                      {item.text}
                    </a>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </aside>
      </div>

      <SearchModal
        open={searchOpen}
        client={searchClient}
        texts={texts}
        onClose={() => setSearchOpen(false)}
        onSelect={navigate}
      />
      <Lightbox item={lightboxItem} texts={texts} onClose={() => setLightboxItem(null)} />
    </div>
  );
}
