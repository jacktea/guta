import { useState } from "react";
import { buildDocRoute, buildFolderRoute, buildTagRoute, type SiteRoute } from "../router.ts";
import type { SiteTexts } from "../i18n.ts";
import type { SiteNode, SiteTag } from "../types.ts";
import { IconChevronDown, IconChevronRight, IconTag, NodeTypeIcon } from "./Icons.tsx";

interface NavTreeProps {
  tree: readonly SiteNode[];
  tags: readonly SiteTag[];
  route: SiteRoute;
  texts: SiteTexts;
  defaultExpanded: ReadonlySet<string>;
  onNavigate: () => void;
}

export function NavTree({
  tree,
  tags,
  route,
  texts,
  defaultExpanded,
  onNavigate,
}: NavTreeProps) {
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(defaultExpanded));

  const toggle = (id: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const renderNodes = (nodes: readonly SiteNode[], depth = 0) => (
    <ul className="gota-nav-list">
      {nodes.map((node) => {
        const hasChildren = Boolean(node.children?.length);
        const isExpanded = expanded.has(node.id) || defaultExpanded.has(node.id);
        const isPureFolder = node.is_folder && !node.is_page_as_folder;
        const isActive =
          (route.kind === "doc" && route.nodeId === node.id) ||
          (route.kind === "folder" && route.nodeId === node.id);

        const href = isPureFolder ? buildFolderRoute(node.id) : buildDocRoute(node.id);
        const indentPx = 6 + depth * 14;

        return (
          <li key={node.id} className="gota-nav-item">
            <div
              className={`gota-nav-row${isActive ? " is-active" : ""}`}
              style={{ paddingLeft: indentPx }}
            >
              {hasChildren || isPureFolder ? (
                <button
                  type="button"
                  className="gota-nav-chevron"
                  aria-label={isExpanded ? texts.collapseFolder : texts.expandFolder}
                  aria-expanded={isExpanded}
                  onClick={() => toggle(node.id)}
                >
                  {isExpanded ? <IconChevronDown size={13} /> : <IconChevronRight size={13} />}
                </button>
              ) : (
                <span className="gota-nav-chevron-spacer" aria-hidden="true" />
              )}
              <a
                href={href}
                className={`gota-nav-link${isPureFolder ? " is-folder" : ""}`}
                title={node.title || node.id}
                onClick={() => {
                  if (isPureFolder && !isExpanded) {
                    toggle(node.id);
                  }
                  onNavigate();
                }}
              >
                <span className="gota-nav-icon" aria-hidden="true">
                  <NodeTypeIcon node={node} expanded={isExpanded} size={14} />
                </span>
                <span className="gota-nav-title">{node.title || node.id}</span>
              </a>
            </div>
            {hasChildren && isExpanded && renderNodes(node.children!, depth + 1)}
          </li>
        );
      })}
    </ul>
  );

  return (
    <nav className="gota-site-nav" aria-label={texts.navTitle}>
      <div className="gota-nav-section">
        {tree.length > 0 ? (
          renderNodes(tree)
        ) : (
          <p className="gota-nav-empty">{texts.emptySiteTitle}</p>
        )}
      </div>

      {tags.length > 0 && (
        <div className="gota-nav-section gota-nav-tags-section">
          <div className="gota-nav-heading">
            <IconTag size={12} />
            <span>{texts.tagsTitle}</span>
          </div>
          <div className="gota-tag-cloud">
            {tags.map((item) => {
              const active = route.kind === "tag" && route.tag === item.tag;
              return (
                <a
                  key={item.tag}
                  href={buildTagRoute(item.tag)}
                  className={`gota-tag-pill${active ? " is-active" : ""}`}
                  onClick={onNavigate}
                >
                  <span>#{item.display || item.tag}</span>
                  <span className="gota-tag-count">{item.count}</span>
                </a>
              );
            })}
          </div>
        </div>
      )}
    </nav>
  );
}
