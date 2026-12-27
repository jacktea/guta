import type {
  ConflictMergePayload,
  ConflictMergeResultPayload,
  ProposalMergePayload,
  ProposalMergeResultPayload,
} from "../conflictMerge.ts";
import type { KdocDiffMergeDecisions } from "@docfabric/kdoc-editor-bundle/diff";
import type { LinkSearchResult } from "../documentLinkPicker.ts";
import type { ThemeDefinition } from "../theme.ts";
import type {
  AckSavedPayload,
  GutaViewMode,
  HostDocumentPayload,
  MygoCall,
} from "../editorHost.ts";

/** Reference to an immutable content-addressed Object in objects/. */
export interface ObjectRef {
  object_id: string;
  filename?: string;
  mime_type?: string;
  byte_size?: number;
  schema_version?: number;
  meta?: Record<string, unknown>;
}

/**
 * Lightweight descriptor used by the plugin registry to match a Node to its
 * Document Plugin before the full payload is loaded.
 */
export interface ActiveNodeDescriptor {
  doc_id: string;
  title: string;
  doc_type?: string;
  mime_type?: string;
  filename?: string;
  object_id?: string;
  object_ready?: boolean;
  payload?: ObjectRef | null;
  sidecars?: Record<string, ObjectRef>;
  meta?: Record<string, unknown>;
  [key: string]: unknown;
}

/** Full format-agnostic payload pushed by the Go host for the active tab. */
export interface ActiveNodePayload extends HostDocumentPayload {
  tab_id: string;
  doc_id: string;
  title: string;
  doc_type?: string;
  mime_type?: string;
  filename?: string;
  object_id?: string;
  object_url?: string;
  object_ready?: boolean;
  payload?: ObjectRef | null;
  sidecars?: Record<string, ObjectRef>;
  meta?: Record<string, unknown>;
  anchor?: string;
  view_mode: GutaViewMode;
  scroll_top: number;
  page?: number;
  zoom?: number;
  view_state?: Record<string, unknown>;
  rev: number;
  content_hash: string;
  kdoc?: Record<string, unknown> | null;
  markdown_text?: string;
  schema_json?: string;
  no_text_layer?: boolean;
  extraction_notice?: string;
}

/** Structured dirty payload kinds shared with Go PluginFlushPayload. */
export interface PluginDirtyPayload {
  kind?: "kdoc" | "markdown_text" | "drawing_bundle" | "pdf_annotations" | (string & {});
  kdoc?: Record<string, unknown>;
  markdown_text?: string;
  drawing_bundle?: Record<string, unknown>;
  pdf_annotations?: Record<string, unknown>;
}

export type PluginFlushPayload = PluginDirtyPayload;

export interface PluginDirtySnapshot {
  doc_id: string;
  doc_type?: string;
  dirty: boolean;
  edit_seq: number;
  scroll_top: number;
  page?: number;
  zoom?: number;
  view_state?: Record<string, unknown>;
  rev?: number;
  kdoc?: Record<string, unknown> | null;
  dirty_payload?: PluginDirtyPayload | null;
}

export type SaveAckPayload = AckSavedPayload;

export interface ConflictPayload {
  conflict_merge?: ConflictMergePayload | null;
  proposal_merge?: ProposalMergePayload | null;
  [key: string]: unknown;
}

export interface ConflictMergeResult {
  conflict_id?: string;
  proposal_id?: string;
  decisions?: Record<string, string>;
  merged_kdoc?: Record<string, unknown> | null;
  merged_text?: string | null;
  error?: string;
}

export type PluginConflictResult =
  | ConflictMergeResultPayload
  | ProposalMergeResultPayload
  | ConflictMergeResult;

/** Native appearance/locale preferences pushed by the Go host. */
export interface HostPreferences {
  locale: string;
  themeMode: string;
  themeId?: string;
  theme?: ThemeDefinition;
  lightTheme?: ThemeDefinition;
  darkTheme?: ThemeDefinition;
  effectiveThemeMode?: "light" | "dark";
}

export interface PluginHostContext {
  /** BCP-47 locale from the native host (zh-CN / en-US). */
  readonly locale: string;
  /** Active native theme mode: system | light | dark. */
  readonly themeMode: string;
  /** Resolved effective theme definition matching themeMode + system appearance. */
  readonly theme?: ThemeDefinition;
  /** Resolved effective light/dark mode for third-party components. */
  readonly effectiveThemeMode?: "light" | "dark";
  /** Host-owned shortcuts that plugins must not handle themselves. */
  readonly shortcuts: readonly string[];
  /** Raw bridge call to HostBridge methods for host-specific operations. */
  readonly bridgeCall: MygoCall;
  /** Resolve a SHA-256 asset ID to its mygo://asset/<sha256> stream URL. */
  resolveAssetUrl(assetId: string): string;
  /** Upload pasted/dropped bytes through HostBridge.UploadAsset. */
  uploadAsset(file: File): Promise<{ assetId: string; mediaType?: string }>;
  /** Search Vault nodes for [[ document links. */
  searchDocuments(query: string, limit?: number): Promise<LinkSearchResult[]>;
  resolveDocumentTitle?(docId: string): Promise<string | null>;
  getDocumentLinks?(docId: string): Promise<Record<string, unknown> | null>;
  getDrawingPreview?(
    drawingId: string,
    version: number,
  ): Promise<Record<string, unknown> | null>;
  renameNode?(docId: string, title: string): Promise<void>;
  openDocument(docId: string, anchor?: string): Promise<void>;
  notifyDirty(docId: string): void;
  updateSelection?(docId: string, blockIds: string[]): void;
  emitHostShortcut?(shortcut: string, event?: KeyboardEvent): void;
  importDroppedFiles?(files: File[]): Promise<unknown>;
  getScrollTop?(): number;
  setScrollTop?(top: number): void;
  getHostRoot?(): HTMLElement | null;
  readonly initialAssetId?: string;
  readonly initialDocument?: Record<string, unknown>;
}

export interface DocumentPluginCapabilities {
  readonly editable: boolean;
  readonly supportsConflictMerge: boolean;
  readonly supportsAnchorJump: boolean;
}

export interface DocumentPlugin {
  readonly id: string;
  readonly match: (node: ActiveNodeDescriptor) => boolean;
  readonly capabilities: DocumentPluginCapabilities;
  mount(
    container: HTMLElement,
    host: PluginHostContext,
  ): Promise<DocumentPluginInstance>;
}

export interface DocumentPluginInstance {
  load(payload: ActiveNodePayload): Promise<void>;
  probeDirty(): PluginDirtySnapshot;
  flush(): Promise<PluginFlushPayload | null>;
  ackSaved(ack: SaveAckPayload): void;
  getViewState(): Record<string, unknown>;
  scrollToAnchor?(anchor: string): boolean;
  renderConflict?(payload: ConflictPayload): Promise<void>;
  getConflictResult?(): PluginConflictResult | null;
  /** Optional plugin-owned handler for host-routed file drops (e.g. markdown images). */
  handleHostDrop?(files: File[], event: DragEvent): boolean | Promise<boolean>;
  /** Optional host preference update hook (native theme/locale changes). */
  applyHostPreferences?(prefs: HostPreferences): void;
  unmount(): void;
}

/** Optional host-side compatibility facade implemented by the KDoc plugin. */
export interface PluginLegacyHostHooks {
  applyHostDocument?(payload: ActiveNodePayload): boolean;
  refreshHostDocument?(payload: ActiveNodePayload): boolean;
  scrollToBlock?(blockId: string, options?: { highlightMs?: number }): boolean;
  toggleLinksPanel?(): boolean;
  getConflictMergeResult?(): ConflictMergeResultPayload | null;
  getConflictMergePayload?(): ConflictMergePayload | null;
  getConflictMergeDecisions?(): KdocDiffMergeDecisions;
  handleMergeDecisionChange?(
    decisions: KdocDiffMergeDecisions,
    change: { anchorId: string; choice: "left" | "right" },
  ): void;
  getProposalMergeResult?(): ProposalMergeResultPayload | null;
  getProposalMergePayload?(): ProposalMergePayload | null;
  getProposalMergeDecisions?(): KdocDiffMergeDecisions;
  handleProposalMergeDecisionChange?(
    decisions: KdocDiffMergeDecisions,
    change: { anchorId: string; choice: "left" | "right" },
  ): void;
  focusTitle?(selectAll?: boolean): boolean;
  updateTitle?(title: string): void;
  setMarkdownMode?(mode: "source" | "split" | "read"): void;
  exportAnnotatedPDF?(): Promise<void> | void;
  convertToKDoc?(): Promise<void> | void;
  noteEditorReady?(): void;
  handleKdocChange?(kdoc?: unknown): void;
  clearDocument?(): void;
  isDirty?(): boolean;
  getActiveDocId?(): string;
  getSnapshot?(): Record<string, unknown>;
}

export type DocumentPluginInstanceWithHooks = DocumentPluginInstance &
  PluginLegacyHostHooks;
