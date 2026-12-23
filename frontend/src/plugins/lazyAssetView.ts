import { createElement, useEffect, useRef, useState } from "react";
import type { PluginHostContext } from "./types.ts";

export interface LazyAssetFetchStatus {
  node_id?: string;
  object_id?: string;
  state?: string;
  object_ready?: boolean;
  bytes_downloaded?: number;
  total_bytes?: number;
  progress?: number;
  error?: string;
}

export interface LazyAssetFetchViewProps {
  nodeId: string;
  title: string;
  assetId?: string;
  filename?: string;
  mimeType?: string;
  host: PluginHostContext;
  onReady: () => void;
}

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  return `${value.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

/**
 * Lazy Asset Fetch progress view for large remote-only assets. Hooks into the
 * Go HostBridge.FetchNodeAsset / GetAssetFetchStatus / CancelNodeAssetFetch
 * contract with a graceful fallback when lazy fetching is not configured yet.
 */
export function LazyAssetFetchView(props: LazyAssetFetchViewProps) {
  const { nodeId, title, assetId, filename, mimeType, host, onReady } = props;
  const [attempt, setAttempt] = useState(0);
  const [state, setState] = useState("fetching");
  const [downloaded, setDownloaded] = useState(0);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState("");
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const cancelledRef = useRef(false);

  useEffect(() => {
    cancelledRef.current = false;
    let pollTimer: ReturnType<typeof setTimeout> | null = null;
    const clearPoll = () => {
      if (pollTimer !== null) {
        clearTimeout(pollTimer);
        pollTimer = null;
      }
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current);
        timerRef.current = null;
      }
    };
    const applyStatus = (status: LazyAssetFetchStatus | null | undefined) => {
      if (cancelledRef.current || !status) return false;
      const st = typeof status.state === "string" ? status.state : "fetching";
      setDownloaded(Number(status.bytes_downloaded ?? 0));
      setTotal(Number(status.total_bytes ?? 0));
      if (typeof status.error === "string") setError(status.error);
      if (st === "ready" || status.object_ready) {
        setState("ready");
        clearPoll();
        onReady();
        return true;
      }
      if (st === "cancelled") {
        setState("cancelled");
        clearPoll();
        return true;
      }
      if (st === "unavailable" || st === "error") {
        setState(st);
        setError(
          typeof status.error === "string" && status.error
            ? status.error
            : st === "unavailable"
              ? "Lazy Asset Fetch is unavailable in this build."
              : "Asset fetch failed",
        );
        clearPoll();
        return true;
      }
      setState("fetching");
      return false;
    };
    const poll = async () => {
      try {
        const status = await host.bridgeCall<LazyAssetFetchStatus>(
          "HostBridge.GetAssetFetchStatus",
          nodeId,
        );
        if (applyStatus(status)) return;
      } catch {
        // Older host without polling support: keep showing progress.
      }
      if (!cancelledRef.current) {
        pollTimer = setTimeout(() => void poll(), 180);
      }
    };
    const start = async () => {
      setState("fetching");
      setError("");
      setDownloaded(0);
      try {
        const status = await host.bridgeCall<LazyAssetFetchStatus>(
          "HostBridge.FetchNodeAsset",
          nodeId,
        );
        if (cancelledRef.current) return;
        if (!applyStatus(status)) {
          pollTimer = setTimeout(() => void poll(), 180);
        }
      } catch (err) {
        if (cancelledRef.current) return;
        const message = err instanceof Error ? err.message : String(err);
        const unsupported = /not found|unknown method|unavailable|no such method/i.test(
          message,
        );
        setState(unsupported ? "unavailable" : "error");
        setError(
          unsupported
            ? "Lazy Asset Fetch is unavailable in this build; the remote asset cannot be fetched automatically."
            : message,
        );
      }
    };
    void start();
    return () => {
      cancelledRef.current = true;
      clearPoll();
    };
  }, [attempt, host, nodeId, onReady]);

  const cancel = () => {
    cancelledRef.current = true;
    void Promise.resolve(
      host.bridgeCall("HostBridge.CancelNodeAssetFetch", nodeId),
    ).catch(() => {
      // Graceful fallback when the host lacks cancel support.
    });
    setState("cancelled");
  };

  const progressPercent =
    total > 0
      ? Math.max(0, Math.min(100, Math.round((downloaded / total) * 100)))
      : typeof state === "string" && state === "ready"
        ? 100
        : 0;

  return createElement(
    "div",
    {
      className: "gota-lazy-asset-fetch",
      "data-testid": "lazy-asset-fetch",
      "data-state": state,
      "data-node-id": nodeId,
    },
    createElement("h2", { className: "gota-lazy-asset-title" }, "Lazy Asset Fetch"),
    createElement(
      "p",
      { className: "gota-lazy-asset-subtitle" },
      title || filename || "大型文档资产",
    ),
    createElement(
      "p",
      { className: "gota-lazy-asset-meta" },
      [
        filename ? `文件: ${filename}` : null,
        mimeType ? `类型: ${mimeType}` : null,
        assetId ? `Asset: ${assetId.slice(0, 12)}…` : null,
      ]
        .filter(Boolean)
        .join(" · "),
    ),
    state === "fetching"
      ? createElement(
          "p",
          { className: "gota-lazy-asset-status" },
          total > 0
            ? `正在按需下载大资产… ${formatBytes(downloaded)} / ${formatBytes(total)}`
            : "正在按需下载大资产…",
        )
      : null,
    state === "ready"
      ? createElement("p", { className: "gota-lazy-asset-status" }, "资产已就绪")
      : null,
    state === "cancelled"
      ? createElement("p", { className: "gota-lazy-asset-status" }, "已取消下载")
      : null,
    state === "error" || state === "unavailable"
      ? createElement(
          "p",
          { className: "gota-lazy-asset-error", role: "alert" },
          error || "无法按需获取资产",
        )
      : null,
    createElement(
      "div",
      {
        className: "gota-lazy-asset-progress",
        role: "progressbar",
        "aria-valuemin": 0,
        "aria-valuemax": 100,
        "aria-valuenow": progressPercent,
      },
      createElement("div", {
        className: "gota-lazy-asset-progress-bar",
        style: {
          width: `${progressPercent}%`,
          transition: "width 160ms ease",
        },
      }),
    ),
    createElement(
      "div",
      { className: "gota-lazy-asset-actions" },
      state !== "ready" && state !== "cancelled"
        ? createElement(
            "button",
            {
              type: "button",
              className: "gota-lazy-asset-cancel",
              "data-testid": "lazy-asset-cancel",
              onClick: cancel,
            },
            "取消",
          )
        : null,
      state === "cancelled" || state === "error" || state === "unavailable"
        ? createElement(
            "button",
            {
              type: "button",
              className: "gota-lazy-asset-retry",
              "data-testid": "lazy-asset-retry",
              onClick: () => setAttempt((n) => n + 1),
            },
            "重试",
          )
        : null,
    ),
  );
}
