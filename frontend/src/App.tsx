import { useEffect, useMemo, useState } from "react";
import { KdocEditor } from "@docfabric/kdoc-editor-bundle";
import {
  renderMermaidToPng,
  type MermaidPngResult,
} from "@docfabric/kdoc-editor-bundle/renderer";
import {
  GOTA_ALLOWED_IMAGE_SCHEMES,
  GOTA_HOST_SHORTCUTS,
  GOTA_IMAGE_SOURCE_MODE,
  createGotaResourceAdapter,
  createSpikeSampleDocument,
  isValidSha256AssetId,
} from "./editorConfig.ts";

interface MygoBridge {
  call<T = unknown>(method: string, ...args: unknown[]): Promise<T>;
}

declare global {
  interface Window {
    mygo?: MygoBridge;
    __gotaRenderMermaidPng?: (code: string) => Promise<MermaidPngResult>;
    __gotaLastHostShortcut?: string;
    __gotaEditorReady?: boolean;
  }
}

const DEFAULT_SAMPLE_SHA =
  "0000000000000000000000000000000000000000000000000000000000000000";

function MermaidOffscreenWorker() {
  useEffect(() => {
    window.__gotaRenderMermaidPng = async (code: string) => {
      return renderMermaidToPng(code, {
        scale: 2,
        maxWidthPx: 1400,
      });
    };
    return () => {
      delete window.__gotaRenderMermaidPng;
    };
  }, []);

  return <div data-testid="mermaid-worker-ready">mermaid-worker-ready</div>;
}

export function App() {
  const params = useMemo(
    () => new URLSearchParams(window.location.search),
    [],
  );
  const isMermaidWorker = params.get("mode") === "mermaid";
  const paramAsset = params.get("asset");
  const initialAssetId = isValidSha256AssetId(paramAsset ?? undefined)
    ? paramAsset!
    : DEFAULT_SAMPLE_SHA;

  const [assetId, setAssetId] = useState(initialAssetId);

  useEffect(() => {
    if (isMermaidWorker || isValidSha256AssetId(paramAsset ?? undefined)) return;
    let cancelled = false;
    window.mygo
      ?.call<string>("HostBridge.SampleAssetSHA256")
      .then((sha) => {
        if (!cancelled && isValidSha256AssetId(sha)) {
          setAssetId(sha);
        }
      })
      .catch(() => {
        // Ignore when running standalone in Vite browser preview without Go host
      });
    return () => {
      cancelled = true;
    };
  }, [isMermaidWorker, paramAsset]);

  const resourceAdapter = useMemo(() => createGotaResourceAdapter(), []);
  const sampleDoc = useMemo(
    () => createSpikeSampleDocument(assetId),
    [assetId],
  );

  if (isMermaidWorker) {
    return <MermaidOffscreenWorker />;
  }

  return (
    <div className="gota-editor-host">
      <KdocEditor
        key={assetId}
        defaultValue={sampleDoc}
        imageSourceMode={GOTA_IMAGE_SOURCE_MODE}
        allowedImageSchemes={[...GOTA_ALLOWED_IMAGE_SCHEMES]}
        resourceAdapter={resourceAdapter}
        ignoredShortcuts={[...GOTA_HOST_SHORTCUTS]}
        onReady={() => {
          window.__gotaEditorReady = true;
        }}
        onHostShortcut={(shortcut, event) => {
          // Prevent WKWebView from also forwarding the key as an unhandled WebViewKey.
          event.preventDefault();
          window.__gotaLastHostShortcut = shortcut;
          void window.mygo?.call("HostBridge.OnHostShortcut", shortcut);
        }}
      />
    </div>
  );
}
