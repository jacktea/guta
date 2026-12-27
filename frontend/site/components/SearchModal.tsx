import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { buildDocRoute } from "../router.ts";
import {
  buildHighlightSegments,
  type SearchClient,
  type SearchResult,
} from "../search.ts";
import type { SiteTexts } from "../i18n.ts";

interface SearchModalProps {
  open: boolean;
  client: SearchClient;
  texts: SiteTexts;
  onClose: () => void;
  onSelect: (href: string) => void;
}

function HighlightedText({ text, query }: { text: string; query: string }) {
  const segments = buildHighlightSegments(text, query);
  return (
    <>
      {segments.map((seg, i) =>
        seg.match ? (
          <mark key={i} className="guta-search-mark">
            {seg.text}
          </mark>
        ) : (
          <span key={i}>{seg.text}</span>
        ),
      )}
    </>
  );
}

export function SearchModal({ open, client, texts, onClose, onSelect }: SearchModalProps) {
  const inputRef = useRef<HTMLInputElement | null>(null);
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<SearchResult[]>([]);
  const [activeIndex, setActiveIndex] = useState(0);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!open) return;
    setActiveIndex(0);
    setError("");
    setTimeout(() => inputRef.current?.focus(), 0);
    if (!client.isLoaded()) {
      setLoading(true);
      void client
        .ensureLoaded()
        .then(() => setLoading(false))
        .catch(() => {
          setLoading(false);
          setError(texts.searchError);
        });
    }
  }, [open, client, texts.searchError]);

  useEffect(() => {
    if (!open) return;
    const trimmed = query.trim();
    if (!trimmed) {
      setResults([]);
      setActiveIndex(0);
      return;
    }
    let cancelled = false;
    void client
      .search(trimmed)
      .then((items) => {
        if (!cancelled) {
          setResults(items);
          setActiveIndex(0);
        }
      })
      .catch(() => {
        if (!cancelled) setError(texts.searchError);
      });
    return () => {
      cancelled = true;
    };
  }, [open, query, client, texts.searchError]);

  if (!open) return null;

  const choose = (item: SearchResult | undefined) => {
    if (!item) return;
    onSelect(buildDocRoute(item.entry.id));
    onClose();
  };

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      onClose();
      return;
    }
    if (event.key === "ArrowDown") {
      event.preventDefault();
      setActiveIndex((prev) => (results.length > 0 ? (prev + 1) % results.length : 0));
      return;
    }
    if (event.key === "ArrowUp") {
      event.preventDefault();
      setActiveIndex((prev) =>
        results.length > 0 ? (prev - 1 + results.length) % results.length : 0,
      );
      return;
    }
    if (event.key === "Enter" && results[activeIndex]) {
      event.preventDefault();
      choose(results[activeIndex]);
    }
  };

  return (
    <div className="guta-modal-backdrop" role="dialog" aria-modal="true" onClick={onClose} onKeyDown={handleKeyDown}>
      <div className="guta-search-modal" onClick={(e) => e.stopPropagation()}>
        <div className="guta-search-head">
          <input
            ref={inputRef}
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={texts.searchPlaceholder}
            className="guta-search-input"
            aria-label={texts.searchButton}
          />
          <button type="button" className="guta-site-btn" onClick={onClose} aria-label={texts.searchClose}>
            Esc
          </button>
        </div>

        <div className="guta-search-body">
          {loading && <div className="guta-search-status">{texts.searchLoading}</div>}
          {!loading && error && <div className="guta-search-status is-error">{error}</div>}
          {!loading && !error && query.trim() && results.length === 0 && (
            <div className="guta-search-status">{texts.searchNoResults}</div>
          )}
          {!loading && !error && results.length > 0 && (
            <ul className="guta-search-list" role="listbox">
              {results.map((item, idx) => (
                <li key={item.entry.id} role="option" aria-selected={idx === activeIndex}>
                  <button
                    type="button"
                    className={`guta-search-item${idx === activeIndex ? " is-active" : ""}`}
                    onMouseEnter={() => setActiveIndex(idx)}
                    onClick={() => choose(item)}
                  >
                    <div className="guta-search-item-title">
                      <HighlightedText text={item.entry.title || item.entry.id} query={query} />
                    </div>
                    {item.entry.path && (
                      <div className="guta-search-item-path">
                        <HighlightedText text={item.entry.path} query={query} />
                      </div>
                    )}
                    {item.snippet && (
                      <div className="guta-search-item-snippet">
                        <HighlightedText text={item.snippet} query={query} />
                      </div>
                    )}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
        <div className="guta-search-foot">{texts.searchHint}</div>
      </div>
    </div>
  );
}
