export type SiteRoute =
  | { kind: "home" }
  | { kind: "doc"; nodeId: string; blockId?: string }
  | { kind: "folder"; nodeId: string }
  | { kind: "tag"; tag: string };

function safeDecode(segment: string): string {
  try {
    return decodeURIComponent(segment);
  } catch {
    return segment;
  }
}

export function buildHomeRoute(): string {
  return "#/";
}

export function buildDocRoute(nodeId: string, blockId?: string): string {
  const encodedNode = encodeURIComponent(nodeId);
  if (blockId) {
    return `#/doc/${encodedNode}/${encodeURIComponent(blockId)}`;
  }
  return `#/doc/${encodedNode}`;
}

export function buildFolderRoute(nodeId: string): string {
  return `#/folder/${encodeURIComponent(nodeId)}`;
}

export function buildTagRoute(tag: string): string {
  return `#/tag/${encodeURIComponent(tag)}`;
}

export function parseHashRoute(hash: string): SiteRoute {
  const raw = hash.startsWith("#") ? hash.slice(1) : hash;
  const cleaned = raw.split("?")[0] ?? "";
  const normalized = cleaned.startsWith("/") ? cleaned.slice(1) : cleaned;
  if (!normalized) return { kind: "home" };

  const parts = normalized.split("/");
  const head = parts[0];

  if (head === "doc" && parts[1]) {
    const nodeId = safeDecode(parts[1]);
    if (!nodeId) return { kind: "home" };
    if (parts[2]) {
      const blockId = safeDecode(parts[2]);
      if (blockId) return { kind: "doc", nodeId, blockId };
    }
    return { kind: "doc", nodeId };
  }

  if (head === "folder" && parts[1]) {
    const nodeId = safeDecode(parts[1]);
    return nodeId ? { kind: "folder", nodeId } : { kind: "home" };
  }

  if (head === "tag" && parts[1]) {
    const tag = safeDecode(parts[1]);
    return tag ? { kind: "tag", tag } : { kind: "home" };
  }

  return { kind: "home" };
}
