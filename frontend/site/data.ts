import type { DocPayload, SiteData, SiteNode } from "./types.ts";

let cachedSite: SiteData | null = null;
const cachedDocs = new Map<string, DocPayload>();

export async function loadSiteData(force = false): Promise<SiteData> {
  if (cachedSite && !force) return cachedSite;
  const res = await fetch("./data/site.json");
  if (!res.ok) {
    throw new Error(`HTTP ${res.status}`);
  }
  const data = (await res.json()) as SiteData;
  cachedSite = data;
  return data;
}

export async function loadDocPayload(nodeId: string): Promise<DocPayload> {
  const cached = cachedDocs.get(nodeId);
  if (cached) return cached;
  const encoded = encodeURIComponent(nodeId);
  const res = await fetch(`./data/docs/${encoded}.json`);
  if (!res.ok) {
    throw new Error(`HTTP ${res.status}`);
  }
  const data = (await res.json()) as DocPayload;
  cachedDocs.set(nodeId, data);
  return data;
}

export function findSiteNode(tree: readonly SiteNode[], nodeId: string): SiteNode | null {
  for (const node of tree) {
    if (node.id === nodeId) return node;
    if (node.children?.length) {
      const found = findSiteNode(node.children, nodeId);
      if (found) return found;
    }
  }
  return null;
}

export function collectAncestorIds(
  tree: readonly SiteNode[],
  targetId: string,
  trail: string[] = [],
): string[] {
  for (const node of tree) {
    if (node.id === targetId) return trail;
    if (node.children?.length) {
      const found = collectAncestorIds(node.children, targetId, [...trail, node.id]);
      if (found.length > 0 || node.children.some((c) => c.id === targetId)) {
        return found.length > 0 ? found : [...trail, node.id];
      }
    }
  }
  return [];
}

export function flattenSiteNodes(tree: readonly SiteNode[]): Map<string, SiteNode> {
  const map = new Map<string, SiteNode>();
  const walk = (nodes: readonly SiteNode[]) => {
    for (const node of nodes) {
      map.set(node.id, node);
      if (node.children?.length) walk(node.children);
    }
  };
  walk(tree);
  return map;
}
