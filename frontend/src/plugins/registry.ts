import type {
  ActiveNodeDescriptor,
  DocumentPlugin,
} from "./types.ts";

export type {
  ActiveNodeDescriptor,
  ActiveNodePayload,
  ConflictMergeResult,
  ConflictPayload,
  DocumentPlugin,
  DocumentPluginCapabilities,
  DocumentPluginInstance,
  DocumentPluginInstanceWithHooks,
  PluginConflictResult,
  PluginDirtyPayload,
  PluginDirtySnapshot,
  PluginFlushPayload,
  PluginHostContext,
  SaveAckPayload,
} from "./types.ts";

export interface BuiltinPluginRegistration {
  readonly id: string;
  readonly match: (node: ActiveNodeDescriptor) => boolean;
  readonly load: () => Promise<DocumentPlugin>;
}

function effectiveDocType(node: ActiveNodeDescriptor): string {
  const raw = typeof node.doc_type === "string" ? node.doc_type.trim().toLowerCase() : "";
  return raw || "kdoc";
}

/**
 * Built-in official plugins are registered with dynamic import() thunks so
 * Vite emits one lazily-loaded code-split chunk per Document Plugin.
 */
const builtinRegistrations: BuiltinPluginRegistration[] = [
  {
    id: "kdoc",
    match: (node) => effectiveDocType(node) === "kdoc",
    load: () => import("./kdocPlugin.ts").then((m) => m.kdocPlugin),
  },
  {
    id: "markdown",
    match: (node) => effectiveDocType(node) === "markdown",
    load: () => import("./markdownPlugin.ts").then((m) => m.markdownPlugin),
  },
  {
    id: "drawing",
    match: (node) => effectiveDocType(node) === "drawing",
    load: () => import("./drawingPlugin.ts").then((m) => m.drawingPlugin),
  },
  {
    id: "file",
    match: (node) => effectiveDocType(node) === "file",
    load: () => import("./filePlugin.ts").then((m) => m.filePlugin),
  },
];

const pluginCache = new Map<string, Promise<DocumentPlugin>>();
const extraRegistrations: BuiltinPluginRegistration[] = [];

export function listBuiltinPlugins(): readonly BuiltinPluginRegistration[] {
  return [...builtinRegistrations, ...extraRegistrations];
}

/** Register an additional plugin (used by future third-party/local plugins). */
export function registerDocumentPlugin(
  registration: BuiltinPluginRegistration,
): void {
  extraRegistrations.push(registration);
}

/** Find the matching built-in plugin registration for a Node descriptor. */
export function matchDocumentPlugin(
  node: ActiveNodeDescriptor,
): BuiltinPluginRegistration {
  const docType = effectiveDocType(node);
  const byType = [...extraRegistrations, ...builtinRegistrations].find(
    (reg) => {
      if (reg.id === docType) return true;
      return false;
    },
  );
  if (byType) return byType;
  // Use each registration's own match predicate for file/mime fallbacks.
  const extra = [...extraRegistrations, ...builtinRegistrations].find((reg) =>
    reg.match(node),
  );
  return extra ?? builtinRegistrations[builtinRegistrations.length - 1];
}

/** Lazily load a built-in Document Plugin by ID. */
export function loadDocumentPluginById(id: string): Promise<DocumentPlugin> {
  const reg = [...extraRegistrations, ...builtinRegistrations].find(
    (r) => r.id === id,
  );
  if (!reg) {
    return Promise.reject(new Error(`Unknown Document Plugin: ${id}`));
  }
  const cached = pluginCache.get(reg.id);
  if (cached) return cached;
  const pending = reg.load().catch((err) => {
    pluginCache.delete(reg.id);
    throw err;
  });
  pluginCache.set(reg.id, pending);
  return pending;
}

/** Lazily load the Document Plugin matched to a Node descriptor. */
export async function loadDocumentPluginForNode(
  node: ActiveNodeDescriptor,
): Promise<DocumentPlugin> {
  const reg = matchDocumentPlugin(node);
  return loadDocumentPluginById(reg.id);
}

export function clearPluginCacheForTests(): void {
  pluginCache.clear();
}

export { effectiveDocType };
