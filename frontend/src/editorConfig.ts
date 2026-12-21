import type {
  KdocImageSourceMode,
  KdocInsertKind,
  KdocResourceAdapter,
} from "@docfabric/kdoc-editor-bundle";
import { insertKinds as defaultInsertKinds } from "@docfabric/kdoc-editor-bundle/editor/core";
import type {
  KdocImageRef,
  KdocResolvedImage,
} from "@docfabric/kdoc-editor-bundle/renderer";

export const GOTA_IMAGE_SOURCE_MODE: KdocImageSourceMode = "asset-only";
export const GOTA_ALLOWED_IMAGE_SCHEMES = ["mygo"] as const;
export const GOTA_HOST_SHORTCUTS = [
  "Mod-p",
  "Mod-s",
  "Mod-w",
  "Mod-t",
  "Mod-Shift-f",
] as const;

// Gota does not support interactive drawing creation; drawingBlock stays
// renderable for imported .dfpkg snapshots but is hidden from insert menus.
export const GOTA_EXCLUDED_INSERT_KINDS = ["drawingBlock"] as const;
export const GOTA_INSERT_KINDS: readonly KdocInsertKind[] =
  defaultInsertKinds.filter(
    ([kind]) =>
      !(GOTA_EXCLUDED_INSERT_KINDS as readonly string[]).includes(kind),
  ) as readonly KdocInsertKind[];

const SHA256_RE = /^[a-f0-9]{64}$/i;
const DRAWING_ID_RE = /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/;

export function isValidSha256AssetId(assetId: string | undefined): assetId is string {
  return typeof assetId === "string" && SHA256_RE.test(assetId);
}

export function isValidDrawingId(drawingId: string | undefined): drawingId is string {
  return typeof drawingId === "string" && DRAWING_ID_RE.test(drawingId);
}

export function isSafeGotaDrawingSrc(src: string | undefined): src is string {
  if (typeof src !== "string") return false;
  if (!src.startsWith("mygo://drawing/") && !src.startsWith("mygo://asset/")) {
    return false;
  }
  if (src.includes("..") || /[\s\u0000-\u001f]/.test(src)) return false;
  return true;
}

export interface GotaDrawingPreview {
  src: string;
  title?: string;
  widthPx?: number;
  heightPx?: number;
  release?: () => void;
}

export interface GotaResourceAdapterOptions {
  uploadAsset?: (file: File) => Promise<{
    assetId: string;
    mediaType?: string;
    width?: number;
    height?: number;
  }>;
  resolveDocumentTitle?: (
    documentId: string,
    locale: string,
  ) => Promise<{ title: string } | null>;
  getDrawingPreview?: (
    drawingId: string,
    version: number,
    signal?: AbortSignal,
  ) => Promise<GotaDrawingPreview | null>;
}

export function createGotaResourceAdapter(
  options: GotaResourceAdapterOptions = {},
): KdocResourceAdapter {
  return {
    imageSourceMode: GOTA_IMAGE_SOURCE_MODE,
    allowLoopbackHttp: false,
    allowedImageSchemes: [...GOTA_ALLOWED_IMAGE_SCHEMES],
    resolveImage(ref: KdocImageRef): KdocResolvedImage {
      if (!isValidSha256AssetId(ref.assetId)) {
        return {
          status: "denied",
          altText: ref.altText,
        };
      }
      const normalized = ref.assetId.toLowerCase();
      return {
        status: "ready",
        src: `mygo://asset/${normalized}`,
        altText: ref.altText,
      };
    },
    async uploadImage(file: File) {
      if (!options.uploadAsset) {
        throw new Error(
          "Image upload bridge is unavailable; Base64 fallback is disabled in asset-only mode.",
        );
      }
      const uploaded = await options.uploadAsset(file);
      if (!isValidSha256AssetId(uploaded.assetId)) {
        throw new Error(`Invalid assetId returned by host: ${uploaded.assetId}`);
      }
      return {
        assetId: uploaded.assetId.toLowerCase(),
        assetVersion: 1,
        mediaType: uploaded.mediaType,
        width: uploaded.width,
        height: uploaded.height,
      };
    },
    async importExternalImage() {
      throw new Error(
        "External image import is not enabled in bootstrap spike; Base64 fallback is disabled.",
      );
    },
    resolveDocumentTitle(documentId: string, locale: string) {
      if (options.resolveDocumentTitle) {
        return options.resolveDocumentTitle(documentId, locale);
      }
      const bridge = (
        globalThis as {
          window?: {
            mygo?: {
              call?: <T = unknown>(
                method: string,
                ...args: unknown[]
              ) => Promise<T>;
            };
          };
        }
      ).window?.mygo;
      if (!bridge?.call || !documentId) return Promise.resolve(null);
      return bridge
        .call<string>("HostBridge.ResolveDocumentTitle", documentId)
        .then((title) => (typeof title === "string" && title ? { title } : null))
        .catch(() => null);
    },
    async resolveDrawing(
      drawingId: string,
      version: number,
      signal?: AbortSignal,
    ) {
      if (!isValidDrawingId(drawingId) || !Number.isInteger(version) || version < 1) {
        return null;
      }
      const loader = options.getDrawingPreview;
      if (!loader) return null;
      try {
        const resolved = await loader(drawingId, version, signal);
        if (!resolved || !isSafeGotaDrawingSrc(resolved.src)) return null;
        return {
          src: resolved.src,
          title: resolved.title,
          release: resolved.release,
        };
      } catch {
        return null;
      }
    },
  };
}

export function createSpikeSampleDocument(sampleAssetSha256: string) {
  return {
    schema: "kdoc" as const,
    version: 1 as const,
    type: "document" as const,
    content: [
      {
        type: "heading" as const,
        id: "spike-h1",
        attrs: { level: 1 },
        content: [{ type: "text" as const, text: "Gota Desktop Bootstrap Spike" }],
      },
      {
        type: "paragraph" as const,
        id: "spike-p1",
        content: [
          {
            type: "text" as const,
            text: "Single reused ui.WebView rendering @docfabric/kdoc-editor-bundle with mygo://asset streaming and Mod-k hyperlink preservation.",
          },
        ],
      },
      {
        type: "image" as const,
        id: "spike-img-1",
        attrs: {
          assetId: sampleAssetSha256,
          altText: "Gota MyGo Protocol Asset",
        },
      },
    ],
  };
}
