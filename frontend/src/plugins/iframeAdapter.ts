import type {
  ActiveNodeDescriptor,
  ActiveNodePayload,
  ConflictPayload,
  DocumentPlugin,
  DocumentPluginCapabilities,
  DocumentPluginInstance,
  PluginDirtyPayload,
  PluginDirtySnapshot,
  PluginHostContext,
  SaveAckPayload,
} from "./types.ts";

export const IFRAME_PLUGIN_CHANNEL = "gota-plugin";
export const IFRAME_HOST_QUERY = "host=parent";
export const IFRAME_DEFAULT_SANDBOX = "allow-scripts allow-same-origin";
export const IFRAME_SANDBOX = IFRAME_DEFAULT_SANDBOX;
export const IFRAME_MESSAGE_TYPES = [
  "ready",
  "open",
  "dirty",
  "save",
  "error",
  "shortcut",
  "resize",
] as const;

export type IframeMessageType = (typeof IFRAME_MESSAGE_TYPES)[number];

export interface IframeEnvelope<T = unknown> {
  readonly channel: typeof IFRAME_PLUGIN_CHANNEL;
  readonly type: IframeMessageType;
  readonly requestId?: string;
  readonly payload?: T;
}

const MESSAGE_TYPE_SET = new Set<string>(IFRAME_MESSAGE_TYPES);

export function isIframeHostMode(search?: string): boolean {
  const raw =
    search ??
    (typeof window !== "undefined" && window.location
      ? window.location.search
      : "");
  try {
    return new URLSearchParams(raw).get("host") === "parent";
  } catch {
    return false;
  }
}

/** Appends ?host=parent (or &host=parent) to a plugin entry URL. */
export function buildIframePluginUrl(src: string): string {
  const hashIdx = src.indexOf("#");
  const base = hashIdx >= 0 ? src.slice(0, hashIdx) : src;
  const hash = hashIdx >= 0 ? src.slice(hashIdx) : "";
  const queryIdx = base.indexOf("?");
  const path = queryIdx >= 0 ? base.slice(0, queryIdx) : base;
  const query = queryIdx >= 0 ? base.slice(queryIdx + 1) : "";
  const params = new URLSearchParams(query);
  params.set("host", "parent");
  return `${path}?${params.toString()}${hash}`;
}

export function createIframeEnvelope<T = unknown>(
  type: IframeMessageType,
  payload?: T,
  requestId?: string,
): IframeEnvelope<T> {
  return {
    channel: IFRAME_PLUGIN_CHANNEL,
    type,
    ...(requestId ? { requestId } : {}),
    ...(payload !== undefined ? { payload } : {}),
  };
}

export function parseIframeEnvelope(raw: unknown): IframeEnvelope | null {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const rec = raw as Record<string, unknown>;
  if (rec.channel !== IFRAME_PLUGIN_CHANNEL) return null;
  if (typeof rec.type !== "string" || !MESSAGE_TYPE_SET.has(rec.type)) {
    return null;
  }
  const envelope: {
    channel: typeof IFRAME_PLUGIN_CHANNEL;
    type: IframeMessageType;
    requestId?: string;
    payload?: unknown;
  } = {
    channel: IFRAME_PLUGIN_CHANNEL,
    type: rec.type as IframeMessageType,
  };
  if (typeof rec.requestId === "string" && rec.requestId.length <= 128) {
    envelope.requestId = rec.requestId;
  }
  if (rec.payload !== undefined) {
    envelope.payload = rec.payload;
  }
  return envelope;
}

export function postIframeEnvelope<T = unknown>(
  target: Pick<Window, "postMessage"> | null | undefined,
  envelope: IframeEnvelope<T>,
  targetOrigin = "*",
): boolean {
  if (!target || typeof target.postMessage !== "function") return false;
  try {
    target.postMessage(envelope, targetOrigin);
    return true;
  } catch {
    return false;
  }
}

export interface IframePluginOptions {
  readonly id: string;
  readonly src: string;
  readonly match?: (node: ActiveNodeDescriptor) => boolean;
  readonly capabilities?: Partial<DocumentPluginCapabilities>;
  readonly sandbox?: string;
  readonly timeoutMs?: number;
  readonly targetOrigin?: string;
}

export interface IframeSaveResponse {
  kind?: string;
  kdoc?: Record<string, unknown>;
  markdown_text?: string;
  drawing_bundle?: Record<string, unknown>;
  pdf_annotations?: Record<string, unknown>;
}

export interface IframePluginInstance extends DocumentPluginInstance {
  readonly iframe: HTMLIFrameElement;
  send<T = unknown>(type: IframeMessageType, payload?: T, requestId?: string): boolean;
}

interface PendingRequest {
  resolve: (value: unknown) => void;
  timer: ReturnType<typeof setTimeout>;
}

/**
 * Restricted iframe Document Plugin adapter skeleton. Plugins hosted in an
 * iframe receive ?host=parent and exchange standard postMessage envelopes
 * (ready/open/dirty/save/error/shortcut/resize) with the main WebView host.
 */
export function createIframePlugin(options: IframePluginOptions): DocumentPlugin {
  const capabilities: DocumentPluginCapabilities = {
    editable: options.capabilities?.editable ?? true,
    supportsConflictMerge: options.capabilities?.supportsConflictMerge ?? false,
    supportsAnchorJump: options.capabilities?.supportsAnchorJump ?? false,
  };
  return {
    id: options.id,
    match: options.match ?? (() => false),
    capabilities,
    async mount(container, host) {
      return mountIframePlugin(options, capabilities, container, host);
    },
  };
}

export const createIframePluginAdapter = createIframePlugin;
export const createIframeAdapter = createIframePlugin;
export const createIframeBridge = createIframePlugin;

async function mountIframePlugin(
  options: IframePluginOptions,
  _capabilities: DocumentPluginCapabilities,
  container: HTMLElement,
  host: PluginHostContext,
): Promise<IframePluginInstance> {
  const doc = container.ownerDocument;
  const win = doc.defaultView ?? (typeof window !== "undefined" ? window : null);
  const iframe = doc.createElement("iframe");
  iframe.setAttribute("sandbox", options.sandbox ?? IFRAME_DEFAULT_SANDBOX);
  iframe.setAttribute("data-gota-plugin-id", options.id);
  iframe.title = `Gota plugin ${options.id}`;
  iframe.src = buildIframePluginUrl(options.src);
  iframe.style.width = "100%";
  iframe.style.height = "100%";
  iframe.style.border = "0";
  container.appendChild(iframe);

  const timeoutMs = options.timeoutMs ?? 10000;
  const targetOrigin = options.targetOrigin ?? "*";
  let currentDocId = "";
  let dirtyState: PluginDirtySnapshot = {
    doc_id: "",
    dirty: false,
    edit_seq: 0,
    scroll_top: 0,
  };
  let viewState: Record<string, unknown> = {};
  const pending = new Map<string, PendingRequest>();
  let requestSeq = 0;

  const send = <T = unknown>(
    type: IframeMessageType,
    payload?: T,
    requestId?: string,
  ): boolean =>
    postIframeEnvelope(
      iframe.contentWindow,
      createIframeEnvelope(type, payload, requestId),
      targetOrigin,
    );

  let resolveReady: (() => void) | null = null;
  const ready = new Promise<void>((resolve) => {
    resolveReady = resolve;
  });
  const readyTimer = setTimeout(() => {
    resolveReady?.();
    resolveReady = null;
  }, timeoutMs);

  const settlePending = (requestId: string | undefined, value: unknown) => {
    if (!requestId) return;
    const entry = pending.get(requestId);
    if (!entry) return;
    clearTimeout(entry.timer);
    pending.delete(requestId);
    entry.resolve(value);
  };

  const onMessage = (event: MessageEvent) => {
    if (!iframe.contentWindow || event.source !== iframe.contentWindow) return;
    const envelope = parseIframeEnvelope(event.data);
    if (!envelope) return;
    switch (envelope.type) {
      case "ready":
        resolveReady?.();
        resolveReady = null;
        break;
      case "dirty": {
        const p = (envelope.payload ?? {}) as Partial<PluginDirtySnapshot>;
        dirtyState = {
          doc_id: typeof p.doc_id === "string" ? p.doc_id : currentDocId,
          doc_type: p.doc_type,
          dirty: Boolean(p.dirty),
          edit_seq: Number.isFinite(p.edit_seq) ? Number(p.edit_seq) : dirtyState.edit_seq,
          scroll_top: Number.isFinite(p.scroll_top)
            ? Number(p.scroll_top)
            : dirtyState.scroll_top,
          page: p.page,
          zoom: p.zoom,
          view_state: p.view_state,
          rev: p.rev,
          kdoc: p.kdoc,
          dirty_payload: p.dirty_payload ?? null,
        };
        if (dirtyState.view_state) {
          viewState = { ...viewState, ...dirtyState.view_state };
        }
        if (currentDocId) host.notifyDirty(currentDocId);
        break;
      }
      case "save": {
        const p = (envelope.payload ?? {}) as IframeSaveResponse & {
          ack?: boolean;
          view_state?: Record<string, unknown>;
        };
        if (p.view_state) viewState = { ...viewState, ...p.view_state };
        settlePending(envelope.requestId, p);
        break;
      }
      case "error": {
        const p = (envelope.payload ?? {}) as { message?: string };
        settlePending(envelope.requestId, {
          error: typeof p.message === "string" ? p.message : "plugin error",
        });
        break;
      }
      case "shortcut": {
        const p = (envelope.payload ?? {}) as { shortcut?: string };
        if (typeof p.shortcut === "string") {
          host.emitHostShortcut?.(p.shortcut);
        }
        break;
      }
      case "resize": {
        const p = (envelope.payload ?? {}) as { height?: number; width?: number };
        if (Number.isFinite(p.height) && Number(p.height) > 0) {
          iframe.style.height = `${Math.round(Number(p.height))}px`;
        }
        if (Number.isFinite(p.width) && Number(p.width) > 0) {
          iframe.style.width = `${Math.round(Number(p.width))}px`;
        }
        break;
      }
      case "open":
        // Child-initiated open requests are not trusted as host navigation.
        break;
    }
  };

  win?.addEventListener("message", onMessage as unknown as EventListener);

  await ready;
  clearTimeout(readyTimer);

  const request = <T = unknown>(
    type: IframeMessageType,
    payload?: unknown,
    timeout = timeoutMs,
  ): Promise<T | null> => {
    requestSeq += 1;
    const requestId = requestSeq.toString();
    return new Promise<T | null>((resolve) => {
      const timer = setTimeout(() => {
        pending.delete(requestId);
        resolve(null);
      }, timeout);
      pending.set(requestId, {
        resolve: (value) => resolve((value ?? null) as T | null),
        timer,
      });
      if (!send(type, payload, requestId)) {
        clearTimeout(timer);
        pending.delete(requestId);
        resolve(null);
      }
    });
  };

  const instance: IframePluginInstance = {
    iframe,
    send,
    async load(payload: ActiveNodePayload) {
      currentDocId = payload.doc_id || "";
      dirtyState = {
        ...dirtyState,
        doc_id: currentDocId,
        doc_type: payload.doc_type,
        dirty: false,
        edit_seq: 0,
        scroll_top: Number.isFinite(payload.scroll_top) ? payload.scroll_top : 0,
        rev: payload.rev,
      };
      const nextViewState = {
        ...(payload.view_state ?? {}),
        ...(payload.page ? { page: payload.page } : {}),
        ...(payload.zoom ? { zoom: payload.zoom } : {}),
      };
      viewState = nextViewState;
      send("open", {
        tab_id: payload.tab_id,
        doc_id: payload.doc_id,
        title: payload.title,
        doc_type: payload.doc_type,
        mime_type: payload.mime_type,
        filename: payload.filename,
        blob_asset_id: payload.blob_asset_id,
        blob_url: payload.blob_url,
        asset_ready: payload.asset_ready,
        preview_svg_asset_id: payload.preview_svg_asset_id,
        preview_png_asset_id: payload.preview_png_asset_id,
        annotations_asset_id: payload.annotations_asset_id,
        anchor: payload.anchor,
        view_mode: payload.view_mode,
        scroll_top: payload.scroll_top,
        view_state: payload.view_state,
        rev: payload.rev,
        content_hash: payload.content_hash,
      });
    },
    probeDirty() {
      return { ...dirtyState, view_state: { ...viewState } };
    },
    async flush(): Promise<PluginDirtyPayload | null> {
      const response = await request<IframeSaveResponse>("save", {
        doc_id: currentDocId,
        edit_seq: dirtyState.edit_seq,
      });
      if (!response || typeof response !== "object" || "error" in response) {
        return null;
      }
      if (response.kind) {
        return response as PluginDirtyPayload;
      }
      return null;
    },
    ackSaved(ack: SaveAckPayload) {
      dirtyState = {
        ...dirtyState,
        doc_id: ack.doc_id || dirtyState.doc_id,
        dirty: false,
        rev: ack.rev,
      };
      send("save", { ack: true, ...ack });
    },
    getViewState() {
      return { ...viewState };
    },
    scrollToAnchor(anchor: string) {
      if (!anchor) return false;
      send("open", { doc_id: currentDocId, anchor });
      return true;
    },
    async renderConflict(payload: ConflictPayload) {
      send("open", { doc_id: currentDocId, conflict: payload });
    },
    getConflictResult() {
      return null;
    },
    unmount() {
      clearTimeout(readyTimer);
      resolveReady?.();
      resolveReady = null;
      for (const entry of pending.values()) {
        clearTimeout(entry.timer);
        entry.resolve(null);
      }
      pending.clear();
      win?.removeEventListener("message", onMessage as unknown as EventListener);
      iframe.remove();
    },
  };
  return instance;
}

export interface IframeChildChannel {
  readonly hostMode: boolean;
  send<T = unknown>(type: IframeMessageType, payload?: T, requestId?: string): boolean;
  on(
    type: IframeMessageType,
    handler: (envelope: IframeEnvelope) => void,
  ): () => void;
  ready(payload?: unknown): boolean;
  open(payload: unknown): boolean;
  dirty(payload: Partial<PluginDirtySnapshot>): boolean;
  save(payload: PluginDirtyPayload, requestId?: string): boolean;
  error(message: string, requestId?: string): boolean;
  shortcut(shortcut: string): boolean;
  resize(width: number, height: number): boolean;
  close(): void;
}

/**
 * Child-side helper for a plugin loaded inside a restricted iframe with
 * ?host=parent. Messages are only accepted from window.parent.
 */
export function connectIframePlugin(
  targetWindow: Window | null = typeof window !== "undefined" ? window : null,
): IframeChildChannel {
  const win = targetWindow;
  const parent = win?.parent ?? null;
  const hostMode = isIframeHostMode(win?.location?.search);
  const listeners = new Map<IframeMessageType, Set<(envelope: IframeEnvelope) => void>>();
  const onMessage = (event: MessageEvent) => {
    if (!parent || event.source !== parent) return;
    const envelope = parseIframeEnvelope(event.data);
    if (!envelope) return;
    const set = listeners.get(envelope.type);
    if (!set) return;
    for (const handler of set) handler(envelope);
  };
  win?.addEventListener("message", onMessage as unknown as EventListener);
  const send = <T = unknown>(
    type: IframeMessageType,
    payload?: T,
    requestId?: string,
  ): boolean => postIframeEnvelope(parent, createIframeEnvelope(type, payload, requestId));
  const emit = (type: IframeMessageType, payload?: unknown, requestId?: string) =>
    hostMode ? send(type, payload, requestId) : false;
  return {
    hostMode,
    send,
    on(type, handler) {
      let set = listeners.get(type);
      if (!set) {
        set = new Set();
        listeners.set(type, set);
      }
      set.add(handler);
      return () => set?.delete(handler);
    },
    ready: (payload) => emit("ready", payload ?? { plugin: true }),
    open: (payload) => emit("open", payload),
    dirty: (payload) => emit("dirty", payload),
    save: (payload, requestId) => emit("save", payload, requestId),
    error: (message, requestId) => emit("error", { message }, requestId),
    shortcut: (shortcut) => emit("shortcut", { shortcut }),
    resize: (width, height) => emit("resize", { width, height }),
    close() {
      win?.removeEventListener("message", onMessage as unknown as EventListener);
      listeners.clear();
    },
  };
}
