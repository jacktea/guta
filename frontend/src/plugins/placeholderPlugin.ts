import type {
  ActiveNodeDescriptor,
  ActiveNodePayload,
  DocumentPlugin,
  PluginDirtyPayload,
  PluginDirtySnapshot,
  PluginHostContext,
} from "./types.ts";

export interface PlaceholderPluginConfig {
  readonly id: string;
  readonly match: (node: ActiveNodeDescriptor) => boolean;
  readonly label: string;
  readonly description: string;
  readonly editable?: boolean;
}

export function createPlaceholderPlugin(
  config: PlaceholderPluginConfig,
): DocumentPlugin {
  return {
    id: config.id,
    match: config.match,
    capabilities: {
      editable: config.editable ?? false,
      supportsConflictMerge: false,
      supportsAnchorJump: false,
    },
    async mount(container, host) {
      return mountPlaceholder(config, container, host);
    },
  };
}

async function mountPlaceholder(
  config: PlaceholderPluginConfig,
  container: HTMLElement,
  _host: PluginHostContext,
) {
  const doc = container.ownerDocument;
  const root = doc.createElement("div");
  root.className = "guta-plugin-placeholder";
  root.setAttribute("data-plugin-id", config.id);
  container.appendChild(root);

  let payload: ActiveNodePayload | null = null;
  let dirty: PluginDirtySnapshot = {
    doc_id: "",
    dirty: false,
    edit_seq: 0,
    scroll_top: 0,
  };

  const render = () => {
    root.innerHTML = "";
    root.setAttribute("data-doc-type", payload?.doc_type ?? config.id);
    const title = doc.createElement("h2");
    title.className = "guta-plugin-placeholder-title";
    title.textContent = payload?.title || config.label;
    root.appendChild(title);
    const badge = doc.createElement("p");
    badge.className = "guta-plugin-placeholder-badge";
    badge.textContent = `${config.label} · ${config.description}`;
    root.appendChild(badge);
    if (payload) {
      const meta = doc.createElement("dl");
      meta.className = "guta-plugin-placeholder-meta";
      const sidecarKeys = payload.sidecars ? Object.keys(payload.sidecars).sort() : [];
      const rows: Array<[string, string]> = [
        ["Document Type", payload.doc_type ?? config.id],
        ["MIME", payload.mime_type ?? "—"],
        ["Filename", payload.filename ?? "—"],
        ["Object", payload.object_id ?? payload.payload?.object_id ?? "—"],
        ["Object Ready", payload.object_ready ? "true" : "false"],
      ];
      if (sidecarKeys.length > 0) {
        rows.push(["Sidecars", sidecarKeys.join(", ")]);
      }
      if (payload.meta && Object.keys(payload.meta).length > 0) {
        rows.push(["Meta", JSON.stringify(payload.meta)]);
      }
      for (const [label, value] of rows) {
        const dt = doc.createElement("dt");
        dt.textContent = label;
        const dd = doc.createElement("dd");
        dd.textContent = value;
        meta.appendChild(dt);
        meta.appendChild(dd);
      }
      root.appendChild(meta);
      if (payload.object_url) {
        const link = doc.createElement("a");
        link.className = "guta-plugin-placeholder-asset-link";
        link.href = payload.object_url;
        link.target = "_blank";
        link.rel = "noopener noreferrer";
        link.textContent = payload.filename ?? "打开原始资产";
        root.appendChild(link);
      }
    }
  };
  render();

  return {
    async load(next: ActiveNodePayload) {
      payload = next;
      dirty = {
        doc_id: next.doc_id ?? "",
        doc_type: next.doc_type ?? config.id,
        dirty: false,
        edit_seq: 0,
        scroll_top: Number.isFinite(next.scroll_top) ? next.scroll_top : 0,
        view_state: next.view_state,
        rev: next.rev,
      };
      render();
    },
    probeDirty() {
      return { ...dirty };
    },
    async flush(): Promise<PluginDirtyPayload | null> {
      return null;
    },
    ackSaved() {
      dirty = { ...dirty, dirty: false };
    },
    getViewState() {
      return dirty.view_state ? { ...dirty.view_state } : { scrollTop: dirty.scroll_top };
    },
    scrollToAnchor() {
      return false;
    },
    unmount() {
      root.remove();
    },
  };
}
