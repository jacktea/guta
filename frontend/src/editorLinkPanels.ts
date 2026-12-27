import { createElement, type ReactNode } from "react";
import type { LinkSearchResult } from "./documentLinkPicker.ts";
import type {
  DocumentLinkEntryPayload,
  DocumentLinksPayload,
  LinkPickerState,
} from "./editorAppShared.ts";

export interface LinkPickerDialogProps {
  state: LinkPickerState;
  inputRef: { current: HTMLInputElement | null };
  onQueryChange: (value: string) => void;
  onCancel: () => void;
  onMoveSelection: (delta: number) => void;
  onSelect: (result: LinkSearchResult) => void;
}

export function renderLinkPickerDialog(
  props: LinkPickerDialogProps,
): ReactNode {
  const { state, inputRef, onQueryChange, onCancel, onMoveSelection, onSelect } = props;
  if (!state.open) return null;
  return createElement(
    "div",
    {
      className: "guta-link-picker",
      "data-testid": "document-link-picker",
      role: "dialog",
      "aria-label": "Insert document link",
      style: {
        position: "fixed",
        left: `${Math.max(8, state.anchor.left)}px`,
        top: `${Math.max(8, state.anchor.top)}px`,
        zIndex: 40,
      },
    },
    createElement("input", {
      ref: inputRef,
      type: "text",
      className: "guta-link-picker-input",
      "data-testid": "document-link-picker-input",
      placeholder: "搜索文档或块…",
      value: state.query,
      onChange: (ev: { target: { value: string } }) => {
        onQueryChange(ev.target.value);
      },
      onKeyDown: (ev: {
        key: string;
        preventDefault?: () => void;
      }) => {
        if (ev.key === "Escape") {
          ev.preventDefault?.();
          onCancel();
          return;
        }
        if (ev.key === "ArrowDown") {
          ev.preventDefault?.();
          onMoveSelection(1);
          return;
        }
        if (ev.key === "ArrowUp") {
          ev.preventDefault?.();
          onMoveSelection(-1);
          return;
        }
        if (ev.key === "Enter") {
          ev.preventDefault?.();
          const choice =
            state.results[state.selectedIndex] ?? state.results[0];
          if (choice) onSelect(choice);
        }
      },
    }),
    state.loading
      ? createElement("div", { className: "guta-link-picker-status" }, "搜索中…")
      : null,
    state.error
      ? createElement("div", { className: "guta-link-picker-error" }, state.error)
      : null,
    createElement(
      "div",
      { className: "guta-link-picker-results" },
      ...state.results.map((result, index) =>
        createElement(
          "button",
          {
            type: "button",
            key: `${result.match_type ?? "hit"}:${result.doc_id}:${result.block_id ?? ""}`,
            className:
              index === state.selectedIndex
                ? "guta-link-picker-option is-selected"
                : "guta-link-picker-option",
            "data-testid": "document-link-option",
            "data-doc-id": result.doc_id,
            ...(result.block_id ? { "data-block-id": result.block_id } : {}),
            onMouseDown: (ev: { preventDefault?: () => void }) =>
              ev.preventDefault?.(),
            onClick: () => onSelect(result),
          },
          createElement("span", { className: "guta-link-picker-title" }, result.title || result.doc_id),
          result.plain_snippet && result.plain_snippet !== result.title
            ? createElement("span", { className: "guta-link-picker-snippet" }, result.plain_snippet)
            : null,
        ),
      ),
    ),
  );
}

export interface DocumentLinksPanelProps {
  linksData: DocumentLinksPayload;
  linksError: string;
  fallbackTitle: string;
  onEntryClick: (entry: DocumentLinkEntryPayload) => void;
}

export function renderDocumentLinksPanel(
  props: DocumentLinksPanelProps,
): ReactNode {
  const { linksData, linksError, fallbackTitle, onEntryClick } = props;
  const renderLinkEntry = (entry: DocumentLinkEntryPayload) =>
    createElement(
      "button",
      {
        type: "button",
        className: "guta-links-entry",
        "data-testid": "document-link-entry",
        "data-doc-id": entry.doc_id,
        ...(entry.block_id ? { "data-block-id": entry.block_id } : {}),
        key: `${entry.doc_id}:${entry.block_id ?? ""}:${entry.occurrence_id ?? ""}`,
        onClick: () => onEntryClick(entry),
      },
      createElement("span", { className: "guta-links-entry-title" }, entry.title || entry.doc_id),
      entry.snippet
        ? createElement("span", { className: "guta-links-entry-snippet" }, entry.snippet)
        : null,
    );
  return createElement(
    "aside",
    {
      className: "guta-links-panel",
      "data-testid": "document-links-panel",
    },
    createElement(
      "div",
      { className: "guta-links-panel-title" },
      `双链 · ${linksData.title || fallbackTitle || "文档"}`,
    ),
    linksError
      ? createElement("div", { className: "guta-links-error" }, linksError)
      : null,
    createElement(
      "section",
      { className: "guta-links-section", "data-testid": "outlinks-section" },
      createElement("h4", null, `出链 (${linksData.outlinks.length})`),
      ...(linksData.outlinks.length > 0
        ? linksData.outlinks.map(renderLinkEntry)
        : [createElement("div", { className: "guta-links-empty" }, "没有出链")]),
    ),
    createElement(
      "section",
      { className: "guta-links-section", "data-testid": "backlinks-section" },
      createElement("h4", null, `反向链接 (${linksData.backlinks.length})`),
      ...(linksData.backlinks.length > 0
        ? linksData.backlinks.map(renderLinkEntry)
        : [createElement("div", { className: "guta-links-empty" }, "没有反向链接")]),
    ),
  );
}
