// TypeScript mirror of internal/sitepublish/types.go.
// Field names must match the exported Go JSON tags verbatim.

import type { ThemeDefinition, ThemeTokens } from "../src/theme.ts";

export type { ThemeDefinition, ThemeTokens };

export interface ThemePair {
  mode: "system" | "light" | "dark" | string;
  light: ThemeDefinition;
  dark: ThemeDefinition;
}

export interface SiteNode {
  id: string;
  kind: "folder" | "document" | string;
  doc_type?: string;
  title: string;
  parent_id?: string;
  sort_order: number;
  tags?: string[];
  created_at: string;
  updated_at: string;
  has_content: boolean;
  is_folder: boolean;
  is_page_as_folder: boolean;
  children?: SiteNode[];
}

export interface SiteTag {
  tag: string;
  display: string;
  count: number;
  node_ids: string[];
}

export interface SiteStats {
  doc_count: number;
  folder_count: number;
  object_count: number;
  tag_count: number;
  total_bytes: number;
  pdf_count: number;
  has_pdf: boolean;
}

export interface SiteData {
  schema_version: number;
  title: string;
  subtitle?: string;
  locale: "zh" | "en" | string;
  vault_id: string;
  generated_at: string;
  root_node_id?: string;
  home_node_id?: string;
  home_is_overview: boolean;
  has_pdf: boolean;
  themes: ThemePair;
  tree: SiteNode[];
  tags: SiteTag[];
  stats: SiteStats;
}

export interface BreadcrumbItem {
  id: string;
  kind: "folder" | "document" | string;
  title: string;
}

export interface DocChildItem {
  id: string;
  kind: "folder" | "document" | string;
  doc_type?: string;
  title: string;
  updated_at: string;
}

export interface DocLink {
  node_id: string;
  title: string;
  block_id?: string;
  kind?: string;
  doc_type?: string;
}

export interface DocAssetRef {
  object_id: string;
  url?: string;
  filename?: string;
  mime_type?: string;
  byte_size?: number;
  missing?: boolean;
}

export interface DocDrawingRef {
  id: string;
  version?: number;
  title?: string;
  width_px?: number;
  height_px?: number;
  svg_url?: string;
  png_url?: string;
  missing?: boolean;
}

export interface DocPDFPayload {
  url?: string;
  filename?: string;
  byte_size?: number;
  annotations_url?: string;
  has_annotations?: boolean;
  missing?: boolean;
}

export interface DocFilePayload {
  url?: string;
  filename?: string;
  mime_type?: string;
  byte_size?: number;
  sha256?: string;
  doc_type?: string;
  excerpt?: string;
  missing?: boolean;
}

export interface DocPayload {
  id: string;
  kind: "folder" | "document" | string;
  doc_type?: string;
  title: string;
  tags?: string[];
  created_at: string;
  updated_at: string;
  content_hash?: string;
  breadcrumbs?: BreadcrumbItem[];
  children?: DocChildItem[];
  body?: Record<string, unknown>;
  markdown_anchors?: Record<string, string>;
  assets?: Record<string, DocAssetRef>;
  drawings?: Record<string, DocDrawingRef>;
  pdf?: DocPDFPayload;
  file?: DocFilePayload;
  outlinks?: DocLink[];
  backlinks?: DocLink[];
  missing_objects?: string[];
  degraded?: boolean;
  degraded_reason?: string;
}

export interface SearchEntry {
  id: string;
  title: string;
  path: string;
  tags: string[];
  doc_type: string;
  excerpt: string;
  body: string;
}

export interface SearchIndex {
  schema_version: number;
  generated_at: string;
  entries: SearchEntry[];
}
