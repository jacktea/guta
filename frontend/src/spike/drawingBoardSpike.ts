/**
 * Live WKWebView spike for @drawing-board/designer under mygo://localhost/.
 *
 * The page mounts <drawing-board-designer>, exercises prepareViewSchema(),
 * toSvg(), svgToPngBlob(), and drives all five layout DedicatedWorker bundles
 * (flow / legacy / sequence / tiered product engines + ELK worker-entry) while
 * recording Worker URLs, MIME headers, errors, CSP violations and timings.
 *
 * The Go side (cmd/guta -spike-drawing-board) loads this page in a hidden
 * WKWebView and evaluates window.__gutaRunDrawingBoardSpike().
 */

interface WorkerTrace {
  url: string;
  name: string;
  type: string;
  state: "created" | "message" | "error" | "messageerror";
  error?: string;
  firstMessageAtMs?: number;
  fetchStatus?: number;
  contentType?: string;
  fetchError?: string;
}

interface EngineTrace {
  engine: string;
  status: string;
  durationMs: number;
  resultEngineId?: string;
  diagnostics?: string[];
}

interface SpikeResult {
  ok: boolean;
  error?: string;
  href: string;
  origin: string;
  userAgent: string;
  startedAt: number;
  visibilityState: string;
  rafFired: boolean;
  windowInnerWidth: number;
  windowInnerHeight: number;
  moduleImportMs: number;
  prepareSchemaMs: number;
  mountMs: number;
  firstFrameMs: number;
  toSvgMs: number;
  svgLength: number;
  svgHasShapeText: boolean;
  pngMs: number;
  pngBytes: number;
  pngType: string;
  pngMagicOk: boolean;
  elementConnected: boolean;
  shadowRootPresent: boolean;
  canvasPresent: boolean;
  elementRect: { width: number; height: number };
  schemaOk: boolean;
  workers: WorkerTrace[];
  workerErrors: string[];
  engines: EngineTrace[];
  consoleErrors: string[];
  consoleWarnings: string[];
  windowErrors: string[];
  cspViolations: string[];
  completedAt: number;
}

declare global {
  interface Window {
    __gutaDrawingBoardSpike?: SpikeResult;
    __gutaDrawingBoardSpikeStage?: string;
    __gutaDrawingBoardSpikeResult?: SpikeResult;
    __gutaRunDrawingBoardSpike?: () => Promise<SpikeResult>;
  }
}

const FLOW_SOURCE = `flowchart TB
  A[Spike Source] --> B[Spike Target]
  B --> C[Worker]`;

const SEQUENCE_SOURCE = `sequenceDiagram
  participant A as Host
  participant B as Worker
  A->>B: layout request
  B-->>A: layout result`;

function errorMessage(error: unknown): string {
  if (error instanceof Error) return `${error.name}: ${error.message}`;
  return String(error);
}

function nextTick(): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, 0);
  });
}

/**
 * Hidden WKWebView windows suspend requestAnimationFrame, so probe it with a
 * bounded wait and record whether a paint frame actually arrived.
 */
async function probeAnimationFrame(timeoutMs: number): Promise<boolean> {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (fired: boolean) => {
      if (settled) return;
      settled = true;
      resolve(fired);
    };
    const timer = setTimeout(() => finish(false), timeoutMs);
    requestAnimationFrame(() => {
      clearTimeout(timer);
      finish(true);
    });
  });
}

function withTimeout<T>(promise: Promise<T>, timeoutMs: number, label: string): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const timer = setTimeout(() => {
      reject(new Error(`timed out after ${timeoutMs}ms waiting for ${label}`));
    }, timeoutMs);
    promise.then(
      (value) => {
        clearTimeout(timer);
        resolve(value);
      },
      (error) => {
        clearTimeout(timer);
        reject(error);
      },
    );
  });
}

function setStage(stage: string) {
  window.__gutaDrawingBoardSpikeStage = stage;
}

let cached: Promise<SpikeResult> | null = null;

async function runSpike(): Promise<SpikeResult> {
  const startedAt = performance.now();
  setStage("starting");
  const result: SpikeResult = {
    ok: false,
    href: window.location.href,
    origin: window.location.origin,
    userAgent: navigator.userAgent,
    startedAt,
    visibilityState: document.visibilityState,
    rafFired: false,
    windowInnerWidth: window.innerWidth,
    windowInnerHeight: window.innerHeight,
    moduleImportMs: 0,
    prepareSchemaMs: 0,
    mountMs: 0,
    firstFrameMs: 0,
    toSvgMs: 0,
    svgLength: 0,
    svgHasShapeText: false,
    pngMs: 0,
    pngBytes: 0,
    pngType: "",
    pngMagicOk: false,
    elementConnected: false,
    shadowRootPresent: false,
    canvasPresent: false,
    elementRect: { width: 0, height: 0 },
    schemaOk: false,
    workers: [],
    workerErrors: [],
    engines: [],
    consoleErrors: [],
    consoleWarnings: [],
    windowErrors: [],
    cspViolations: [],
    completedAt: 0,
  };

  const originalConsoleError = console.error.bind(console);
  const originalConsoleWarn = console.warn.bind(console);
  console.error = (...args: unknown[]) => {
    result.consoleErrors.push(args.map(String).join(" "));
    originalConsoleError(...args);
  };
  console.warn = (...args: unknown[]) => {
    result.consoleWarnings.push(args.map(String).join(" "));
    originalConsoleWarn(...args);
  };
  const onWindowError = (event: ErrorEvent) => {
    result.windowErrors.push(
      `${event.message || "error"} (${event.filename || ""}:${event.lineno || 0})`,
    );
  };
  const onUnhandledRejection = (event: PromiseRejectionEvent) => {
    result.windowErrors.push(`unhandledrejection: ${errorMessage(event.reason)}`);
  };
  const onCspViolation = (event: SecurityPolicyViolationEvent) => {
    result.cspViolations.push(
      `${event.violatedDirective} blocked ${event.blockedURI}`,
    );
  };
  window.addEventListener("error", onWindowError);
  window.addEventListener("unhandledrejection", onUnhandledRejection);
  document.addEventListener("securitypolicyviolation", onCspViolation);

  const workerTraces: WorkerTrace[] = [];
  const NativeWorker = window.Worker;
  window.Worker = class TrackingWorker extends NativeWorker {
    trace: WorkerTrace;
    constructor(url: string | URL, options?: WorkerOptions) {
      super(url, options);
      const trace: WorkerTrace = {
        url: String(url),
        name: options?.name ?? "",
        type: options?.type ?? "classic",
        state: "created",
      };
      this.trace = trace;
      workerTraces.push(trace);
      result.workers = workerTraces;
      const markError = (message: string) => {
        trace.state = "error";
        trace.error = message;
        result.workerErrors.push(`${trace.name || trace.url}: ${message}`);
      };
      this.addEventListener("message", () => {
        if (trace.state === "created") {
          trace.state = "message";
          trace.firstMessageAtMs = performance.now() - startedAt;
        }
      });
      this.addEventListener("error", (event) => {
        const message =
          (event as ErrorEvent).message ||
          `worker error event (filename=${(event as ErrorEvent).filename || ""})`;
        markError(message);
      });
      this.addEventListener("messageerror", () => {
        markError("messageerror");
      });
    }
  } as unknown as typeof Worker;

  try {
    // 1. Dynamic module import + custom element registration.
    setStage("import-designer");
    const importStart = performance.now();
    const mod = await withTimeout(
      import("@drawing-board/designer"),
      15000,
      "dynamic import @drawing-board/designer",
    );
    result.moduleImportMs = performance.now() - importStart;
    setStage("designer-imported");

    if (typeof mod.prepareViewSchema !== "function") {
      throw new Error("prepareViewSchema export missing");
    }
    if (typeof mod.svgToPngBlob !== "function") {
      throw new Error("svgToPngBlob export missing");
    }
    if (customElements.get("drawing-board-designer") === undefined) {
      throw new Error("<drawing-board-designer> was not registered");
    }

    // 2. prepareViewSchema() on a compiled Mermaid ViewSchema v1.
    setStage("prepare-schema");
    const prepareStart = performance.now();
    const compiled = mod.compileMermaidDocument(FLOW_SOURCE);
    if (!compiled.schema) {
      throw new Error(
        `compileMermaidDocument failed: ${compiled.diagnostics.map((d) => d.message).join("; ")}`,
      );
    }
    const prepared = mod.prepareViewSchema(compiled.schema);
    if (!prepared.ok) {
      throw new Error(
        `prepareViewSchema failed: ${prepared.error.code} ${prepared.error.message}`,
      );
    }
    result.schemaOk = true;
    result.prepareSchemaMs = performance.now() - prepareStart;

    // 3. Mount <drawing-board-designer> and wait for first frame.
    setStage("mount");
    const container = document.getElementById("spike-root");
    if (!container) throw new Error("missing #spike-root");
    const mountStart = performance.now();
    const element = document.createElement(
      "drawing-board-designer",
    ) as import("@drawing-board/designer").DrawingBoardDesignerElement;
    // The component requires both host inputs before rendering the canvas
    // shell; an empty model list is valid for decoration-only schemas.
    element.modelElements = [];
    element.viewSchema = prepared.schema;
    container.appendChild(element);
    await withTimeout(element.updateComplete, 15000, "designer updateComplete");
    // Hidden WKWebView windows throttle requestAnimationFrame; record the
    // probe and use macrotask turns for the DOM-mount first-frame proxy.
    result.rafFired = await probeAnimationFrame(150);
    await nextTick();
    await nextTick();
    setStage("mounted");
    const mountDone = performance.now();
    result.mountMs = mountDone - mountStart;
    result.firstFrameMs = mountDone - startedAt;

    result.elementConnected = element.isConnected;
    result.shadowRootPresent = Boolean(element.shadowRoot);
    const canvas =
      element.shadowRoot?.querySelector<HTMLElement>('[part="canvas"]') ??
      element.shadowRoot?.querySelector<HTMLElement>(".x6-graph") ??
      null;
    result.canvasPresent = Boolean(canvas);
    const rect = element.getBoundingClientRect();
    result.elementRect = { width: rect.width, height: rect.height };
    if (!result.elementConnected) throw new Error("designer element not connected");
    if (!result.shadowRootPresent) throw new Error("designer shadowRoot missing");
    if (!result.canvasPresent) throw new Error("designer canvas stage missing");
    if (rect.width <= 0 || rect.height <= 0) {
      throw new Error(
        `designer element has zero size (${rect.width}x${rect.height})`,
      );
    }

    // 4. toSvg({ preserveDimensions: true }).
    setStage("to-svg");
    const svgStart = performance.now();
    const svg = await withTimeout(
      element.toSvg({ preserveDimensions: true }),
      10000,
      "toSvg()",
    );
    result.toSvgMs = performance.now() - svgStart;
    result.svgLength = svg.length;
    result.svgHasShapeText =
      svg.includes("Spike Source") && svg.includes("Spike Target");
    if (!svg.includes("<svg") || !svg.includes("</svg>")) {
      throw new Error("toSvg did not return an SVG document");
    }

    // 5. svgToPngBlob().
    setStage("svg-to-png");
    const pngStart = performance.now();
    const pngBlob = await withTimeout(
      mod.svgToPngBlob(svg, { scale: 1 }),
      10000,
      "svgToPngBlob()",
    );
    result.pngMs = performance.now() - pngStart;
    result.pngType = pngBlob.type;
    result.pngBytes = pngBlob.size;
    const pngBytes = new Uint8Array(await pngBlob.arrayBuffer());
    result.pngMagicOk =
      pngBytes.length >= 8 &&
      pngBytes[0] === 0x89 &&
      pngBytes[1] === 0x50 &&
      pngBytes[2] === 0x4e &&
      pngBytes[3] === 0x47;
    if (!result.pngMagicOk) {
      throw new Error(
        `svgToPngBlob did not produce PNG magic (type=${pngBlob.type}, bytes=${pngBlob.size})`,
      );
    }

    // 6. Drive all five layout DedicatedWorkers via previewAutoLayoutAsync.
    setStage("layout-workers");
    // Each engine is selected explicitly; sequence is selected through the
    // auto strategy because the public setLayoutEngine() intentionally only
    // accepts product-facing engine names.
    const flowSchema = prepared.schema;
    const seqCompiled = mod.compileMermaidDocument(SEQUENCE_SOURCE);
    if (!seqCompiled.schema) {
      throw new Error("sequence compileMermaidDocument failed");
    }
    const seqPrepared = mod.prepareViewSchema(seqCompiled.schema);
    if (!seqPrepared.ok) {
      throw new Error(
        `sequence prepareViewSchema failed: ${seqPrepared.error.message}`,
      );
    }

    const runEngine = async (
      engine: "flowchart" | "legacy-v1" | "tiered-architecture" | "elk" | "auto",
      schema: typeof flowSchema,
      label: string,
    ) => {
      setStage(`engine:${label}`);
      element.setLayoutEngine(engine);
      element.viewSchema = schema;
      await withTimeout(element.updateComplete, 5000, `${label} updateComplete`);
      const started = performance.now();
      const outcome = await withTimeout(
        element.previewAutoLayoutAsync({
          scope: "view",
          direction: "TB",
          reselectPorts: true,
          reroute: "all",
        }),
        15000,
        `${label} previewAutoLayoutAsync`,
      );
      const durationMs = performance.now() - started;
      const trace: EngineTrace = {
        engine: label,
        status: outcome.status,
        durationMs,
        diagnostics:
          outcome.status === "preview"
            ? []
            : outcome.diagnostics.map((d) => `${d.code}: ${d.message}`),
      };
      if (outcome.status === "preview") {
        trace.resultEngineId = outcome.preview.result.engine.id;
      }
      result.engines.push(trace);
      return outcome;
    };

    await runEngine("flowchart", flowSchema, "flow-product-worker");
    await runEngine("legacy-v1", flowSchema, "legacy-product-worker");
    await runEngine("tiered-architecture", flowSchema, "tiered-product-worker");
    await runEngine("elk", flowSchema, "worker-entry-elk");
    await runEngine("auto", seqPrepared.schema, "sequence-product-worker");

    // Give workers a moment to settle any late error events.
    await new Promise((resolve) => setTimeout(resolve, 100));

    // 7. Verify captured worker URLs fetch with JavaScript MIME over mygo://.
    setStage("fetch-workers");
    for (const trace of workerTraces) {
      try {
        const response = await fetch(trace.url);
        trace.fetchStatus = response.status;
        trace.contentType = response.headers.get("content-type") ?? "";
      } catch (error) {
        trace.fetchError = errorMessage(error);
      }
    }

    // 8. Validate all expectations.
    setStage("validate");
    const workerFailures = workerTraces.filter(
      (trace) =>
        trace.state === "error" ||
        trace.state === "messageerror" ||
        trace.fetchError ||
        trace.fetchStatus !== 200 ||
        !/javascript/i.test(trace.contentType ?? ""),
    );
    if (workerFailures.length > 0) {
      throw new Error(
        `worker failures: ${workerFailures
          .map(
            (t) =>
              `${t.name || t.url} state=${t.state} status=${t.fetchStatus} ct=${t.contentType} err=${t.error ?? t.fetchError ?? ""}`,
          )
          .join("; ")}`,
      );
    }
    if (result.workerErrors.length > 0) {
      throw new Error(`worker errors: ${result.workerErrors.join("; ")}`);
    }
    if (workerTraces.length < 5) {
      throw new Error(
        `expected at least 5 DedicatedWorker instances, got ${workerTraces.length}`,
      );
    }
    if (result.engines.some((engine) => engine.status !== "preview")) {
      throw new Error(
        `layout preview failed: ${result.engines
          .filter((e) => e.status !== "preview")
          .map((e) => `${e.engine}=${e.status} (${(e.diagnostics ?? []).join(", ")})`)
          .join("; ")}`,
      );
    }
    if (result.cspViolations.length > 0) {
      throw new Error(`CSP violations: ${result.cspViolations.join("; ")}`);
    }
    if (result.windowErrors.length > 0) {
      throw new Error(`window errors: ${result.windowErrors.join("; ")}`);
    }

    result.ok = true;
    result.completedAt = performance.now() - startedAt;
    setStage("done");
    return result;
  } catch (error) {
    result.ok = false;
    result.error = `${errorMessage(error)} (stage=${window.__gutaDrawingBoardSpikeStage ?? "unknown"})`;
    result.completedAt = performance.now() - startedAt;
    setStage("done");
    return result;
  } finally {
    console.error = originalConsoleError;
    console.warn = originalConsoleWarn;
    window.removeEventListener("error", onWindowError);
    window.removeEventListener("unhandledrejection", onUnhandledRejection);
    document.removeEventListener("securitypolicyviolation", onCspViolation);
    window.__gutaDrawingBoardSpike = result;
    window.__gutaDrawingBoardSpikeResult = result;
  }
}

window.__gutaRunDrawingBoardSpike = () => {
  if (!cached) {
    cached = runSpike().catch((error) => {
      const fallback: SpikeResult = {
        ok: false,
        error: `unhandled spike rejection: ${errorMessage(error)}`,
        href: window.location.href,
        origin: window.location.origin,
        userAgent: navigator.userAgent,
        startedAt: 0,
        visibilityState: document.visibilityState,
        rafFired: false,
        windowInnerWidth: window.innerWidth,
        windowInnerHeight: window.innerHeight,
        moduleImportMs: 0,
        prepareSchemaMs: 0,
        mountMs: 0,
        firstFrameMs: 0,
        toSvgMs: 0,
        svgLength: 0,
        svgHasShapeText: false,
        pngMs: 0,
        pngBytes: 0,
        pngType: "",
        pngMagicOk: false,
        elementConnected: false,
        shadowRootPresent: false,
        canvasPresent: false,
        elementRect: { width: 0, height: 0 },
        schemaOk: false,
        workers: [],
        workerErrors: [],
        engines: [],
        consoleErrors: [],
        consoleWarnings: [],
        windowErrors: [],
        cspViolations: [],
        completedAt: 0,
      };
      window.__gutaDrawingBoardSpike = fallback;
      window.__gutaDrawingBoardSpikeResult = fallback;
      return fallback;
    });
  }
  return cached;
};
