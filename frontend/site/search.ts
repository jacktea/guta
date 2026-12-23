import type { SearchEntry, SearchIndex } from "./types.ts";

export interface HighlightSegment {
  text: string;
  match: boolean;
}

export interface SearchResult {
  entry: SearchEntry;
  score: number;
  snippet: string;
}

export type FetchLike = (url: string) => Promise<Response>;

const HAS_CJK_RE = /[\u3400-\u9fff\uf900-\ufaff\u3040-\u30ff\uac00-\ud7af]/;

function tokenizeQuery(query: string): string[] {
  return query
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .filter((token) => token.length > 0);
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function matchTokenInText(text: string, token: string): { matched: boolean; exact: boolean; prefix: boolean } {
  const lower = text.toLowerCase();
  if (!lower) return { matched: false, exact: false, prefix: false };
  if (lower === token) return { matched: true, exact: true, prefix: true };
  if (HAS_CJK_RE.test(token)) {
    return {
      matched: lower.includes(token),
      exact: false,
      prefix: lower.startsWith(token),
    };
  }
  const wordPrefix = new RegExp(`(?:^|[^a-z0-9_])${escapeRegExp(token)}`);
  if (wordPrefix.test(lower)) {
    return { matched: true, exact: false, prefix: true };
  }
  return { matched: lower.includes(token), exact: false, prefix: false };
}

function scoreField(text: string, token: string, baseWeight: number): number {
  const m = matchTokenInText(text, token);
  if (!m.matched) return 0;
  if (m.exact) return baseWeight * 1.5;
  if (m.prefix) return baseWeight * 1.25;
  return baseWeight * 0.75;
}

function buildSnippet(entry: SearchEntry, tokens: string[]): string {
  const candidates = [entry.excerpt, entry.body].filter((s) => s && s.trim());
  for (const text of candidates) {
    const lower = text.toLowerCase();
    for (const token of tokens) {
      const idx = lower.indexOf(token);
      if (idx >= 0) {
        const start = Math.max(0, idx - 32);
        const end = Math.min(text.length, idx + token.length + 72);
        const prefix = start > 0 ? "…" : "";
        const suffix = end < text.length ? "…" : "";
        return `${prefix}${text.slice(start, end).trim()}${suffix}`;
      }
    }
  }
  const fallback = entry.excerpt || entry.body || "";
  return fallback.length > 100 ? `${fallback.slice(0, 100)}…` : fallback;
}

export function searchEntries(entries: readonly SearchEntry[], query: string, limit = 50): SearchResult[] {
  const tokens = tokenizeQuery(query);
  if (tokens.length === 0) return [];

  const results: SearchResult[] = [];
  for (const entry of entries) {
    let total = 0;
    let allTokensMatched = true;
    const tagText = (entry.tags ?? []).join(" ");

    for (const token of tokens) {
      const titleScore = scoreField(entry.title ?? "", token, 100);
      const tagsScore = scoreField(tagText, token, 60);
      const pathScore = scoreField(entry.path ?? "", token, 35);
      const excerptScore = scoreField(entry.excerpt ?? "", token, 22);
      const bodyScore = scoreField(entry.body ?? "", token, 10);
      const tokenScore = titleScore + tagsScore + pathScore + excerptScore + bodyScore;
      if (tokenScore <= 0) {
        allTokensMatched = false;
        break;
      }
      total += tokenScore;
    }

    if (!allTokensMatched || total <= 0) continue;
    results.push({
      entry,
      score: total,
      snippet: buildSnippet(entry, tokens),
    });
  }

  results.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score;
    return a.entry.title.localeCompare(b.entry.title);
  });

  return results.slice(0, Math.max(1, limit));
}

export function buildHighlightSegments(text: string, query: string): HighlightSegment[] {
  const tokens = tokenizeQuery(query);
  if (!text || tokens.length === 0) {
    return text ? [{ text, match: false }] : [];
  }

  const pattern = tokens
    .slice()
    .sort((a, b) => b.length - a.length)
    .map(escapeRegExp)
    .join("|");
  const re = new RegExp(`(${pattern})`, "gi");

  const segments: HighlightSegment[] = [];
  let lastIndex = 0;
  for (const match of text.matchAll(re)) {
    const start = match.index ?? 0;
    if (start > lastIndex) {
      segments.push({ text: text.slice(lastIndex, start), match: false });
    }
    if (match[0]) {
      segments.push({ text: match[0], match: true });
    }
    lastIndex = start + match[0].length;
  }
  if (lastIndex < text.length) {
    segments.push({ text: text.slice(lastIndex), match: false });
  }
  return segments;
}

export interface SearchClient {
  ensureLoaded: () => Promise<SearchEntry[]>;
  search: (query: string, limit?: number) => Promise<SearchResult[]>;
  isLoaded: () => boolean;
}

export function createSearchClient(
  fetchImpl: FetchLike = (url) => fetch(url),
  indexUrl = "./data/search.json",
): SearchClient {
  let cached: SearchEntry[] | null = null;
  let pending: Promise<SearchEntry[]> | null = null;

  const ensureLoaded = async (): Promise<SearchEntry[]> => {
    if (cached !== null) return cached;
    if (pending) return pending;

    pending = (async () => {
      const res = await fetchImpl(indexUrl);
      if (!res.ok) {
        throw new Error(`Failed to load search index: HTTP ${res.status}`);
      }
      const data = (await res.json()) as Partial<SearchIndex>;
      cached = Array.isArray(data.entries) ? data.entries : [];
      return cached;
    })();

    try {
      return await pending;
    } finally {
      pending = null;
    }
  };

  return {
    ensureLoaded,
    isLoaded: () => cached !== null,
    async search(query: string, limit = 50): Promise<SearchResult[]> {
      const entries = await ensureLoaded();
      return searchEntries(entries, query, limit);
    },
  };
}
