#!/usr/bin/env node
/**
 * Sync and verify the vendored @drawing-board/designer compiled tarball.
 *
 * Usage:
 *   node scripts/sync-drawing-board-tarball.mjs [drawing-board-repo-path] [--no-install] [--skip-build]
 *   node scripts/sync-drawing-board-tarball.mjs --check
 *
 * Sync builds packages/designer in the upstream drawing-board repo (without
 * modifying or committing unrelated upstream changes), packs the compiled
 * dist/ output into an offline .tgz under frontend/vendor/, updates
 * frontend/package.json, then verifies offline frozen install + vite build.
 */
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const DEFAULT_SOURCE_REPO = "/Users/xiaogang/github/jacktea/drawing-board";
const PACKAGE_NAME = "@drawing-board/designer";
const REQUIRED_TARBALL_FILES = [
  "package.json",
  "dist/designer.js",
  "dist/svg.js",
  "dist/v2-layout.js",
  "dist/index.d.ts",
  "dist/svg.d.ts",
  "dist/v2-layout.d.ts",
];
// The five layout DedicatedWorker bundles emitted by the upstream designer
// build: four product-engine workers plus the ELK worker entry.
const REQUIRED_WORKER_PREFIXES = [
  "dist/assets/flow-product-worker-",
  "dist/assets/legacy-product-worker-",
  "dist/assets/sequence-product-worker-",
  "dist/assets/tiered-product-worker-",
  "dist/assets/worker-entry-",
];

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const frontendDir = join(repoRoot, "frontend");
const frontendDistAssetsDir = join(frontendDir, "dist", "assets");
const vendorDir = join(frontendDir, "vendor");
const frontendPkgPath = join(frontendDir, "package.json");
const viteConfigPath = join(frontendDir, "vite.config.ts");
const lockfilePath = join(frontendDir, "pnpm-lock.yaml");

/** @param {string} message @returns {never} */
function fail(message) {
  console.error(`[sync-drawing-board-tarball] FAIL: ${message}`);
  process.exit(1);
}

/**
 * @param {string} command
 * @param {string[]} args
 * @param {string} cwd
 * @param {{ capture?: boolean }} [options]
 */
function run(command, args, cwd, options = {}) {
  const capture = options.capture ?? false;
  const result = spawnSync(command, args, {
    cwd,
    encoding: "utf8",
    stdio: capture ? "pipe" : "inherit",
  });
  if (result.error) {
    fail(`${command} ${args.join(" ")} failed: ${result.error.message}`);
  }
  if (result.status !== 0) {
    const details = capture
      ? `\n${result.stdout ?? ""}\n${result.stderr ?? ""}`
      : "";
    fail(
      `${command} ${args.join(" ")} exited with status ${result.status}${details}`,
    );
  }
  return result.stdout ?? "";
}

function readJson(filePath) {
  return JSON.parse(readFileSync(filePath, "utf8"));
}

function tarballName(version) {
  return `drawing-board-designer-${version}.tgz`;
}

/** @param {string} tarballPath */
function inspectTarball(tarballPath) {
  if (!existsSync(tarballPath)) {
    fail(`Tarball not found: ${tarballPath}`);
  }
  const bytes = readFileSync(tarballPath);
  const listing = run("tar", ["-tzf", tarballPath], repoRoot, {
    capture: true,
  });
  const rawEntries = listing
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);

  if (rawEntries.length === 0) {
    fail(`Tarball is empty: ${tarballPath}`);
  }

  const normalizedFiles = [];
  for (const raw of rawEntries) {
    if (raw.endsWith("/")) continue;
    const stripped = raw.replace(/^\.\//, "").replace(/^package\//, "");
    if (!stripped) continue;

    if (
      stripped === "src" ||
      stripped.startsWith("src/") ||
      stripped.includes("/src/")
    ) {
      fail(`Tarball contains forbidden source path: ${raw}`);
    }
    if (
      stripped.endsWith(".ts") &&
      !stripped.endsWith(".d.ts") &&
      !stripped.endsWith(".d.mts") &&
      !stripped.endsWith(".d.cts")
    ) {
      fail(`Tarball contains raw TypeScript source file: ${raw}`);
    }
    if (
      stripped !== "package.json" &&
      stripped !== "README.md" &&
      !stripped.startsWith("dist/")
    ) {
      fail(
        `Tarball contains unexpected file outside dist/, package.json, and README.md: ${raw}`,
      );
    }
    normalizedFiles.push(stripped);
  }

  const fileSet = new Set(normalizedFiles);
  for (const required of REQUIRED_TARBALL_FILES) {
    if (!fileSet.has(required)) {
      fail(`Tarball missing required compiled file: ${required}`);
    }
  }

  const workerFiles = [];
  for (const workerPrefix of REQUIRED_WORKER_PREFIXES) {
    const matches = normalizedFiles.filter(
      (entry) => entry.startsWith(workerPrefix) && entry.endsWith(".js"),
    );
    if (matches.length === 0) {
      fail(
        `Tarball missing DedicatedWorker bundle matching ${workerPrefix}*.js`,
      );
    }
    workerFiles.push(...matches);
  }
  const uniqueWorkers = [...new Set(workerFiles)];
  if (uniqueWorkers.length < REQUIRED_WORKER_PREFIXES.length) {
    fail(
      `Tarball contains only ${uniqueWorkers.length} layout DedicatedWorker bundles, expected at least ${REQUIRED_WORKER_PREFIXES.length}`,
    );
  }

  const pkgText = run(
    "tar",
    ["-xOzf", tarballPath, "package/package.json"],
    repoRoot,
    { capture: true },
  );
  const pkg = JSON.parse(pkgText);
  if (pkg.name !== PACKAGE_NAME) {
    fail(
      `Tarball package.json name mismatch: expected ${PACKAGE_NAME}, got ${pkg.name}`,
    );
  }
  if (!pkg.version) {
    fail("Tarball package.json has no version");
  }
  if (pkgText.includes("workspace:")) {
    fail("Tarball package.json still contains workspace protocol");
  }

  return {
    version: String(pkg.version),
    fileCount: normalizedFiles.length,
    workerFiles: uniqueWorkers,
    sha256: createHash("sha256").update(bytes).digest("hex"),
    integrity: `sha512-${createHash("sha512").update(bytes).digest("base64")}`,
    sizeBytes: statSync(tarballPath).size,
  };
}

function verifyFrontendConfig(filename, info) {
  const expectedSpec = `file:./vendor/${filename}`;
  const pkg = readJson(frontendPkgPath);
  const actualSpec = pkg.dependencies?.[PACKAGE_NAME];
  if (actualSpec !== expectedSpec) {
    fail(
      `frontend/package.json dependency ${PACKAGE_NAME} expected "${expectedSpec}", got ${JSON.stringify(actualSpec)}`,
    );
  }

  if (!existsSync(viteConfigPath)) {
    fail("frontend/vite.config.ts is missing");
  }
  const viteConfig = readFileSync(viteConfigPath, "utf8");
  const excludePattern =
    /optimizeDeps\s*:\s*\{[\s\S]*?exclude\s*:\s*\[[\s\S]*?["']@drawing-board\/designer["']/;
  if (!excludePattern.test(viteConfig)) {
    fail(
      `frontend/vite.config.ts must exclude ${PACKAGE_NAME} in optimizeDeps.exclude`,
    );
  }

  if (!existsSync(lockfilePath)) {
    fail("frontend/pnpm-lock.yaml is missing");
  }
  const lockfile = readFileSync(lockfilePath, "utf8");
  const expectedLockKey = `${PACKAGE_NAME}@file:vendor/${filename}`;
  if (!lockfile.includes(expectedLockKey)) {
    fail(`frontend/pnpm-lock.yaml missing local entry ${expectedLockKey}`);
  }
  if (!lockfile.includes(`integrity: ${info.integrity}`)) {
    fail(
      `frontend/pnpm-lock.yaml integrity does not match ${filename} (${info.integrity})`,
    );
  }
  if (!lockfile.includes(`tarball: file:vendor/${filename}`)) {
    fail(
      `frontend/pnpm-lock.yaml missing tarball reference file:vendor/${filename}`,
    );
  }
}

function verifyInstalledPackage(info) {
  const installedDir = join(
    frontendDir,
    "node_modules",
    "@drawing-board",
    "designer",
  );
  if (!existsSync(installedDir)) {
    fail(
      `Installed package missing at ${relative(repoRoot, installedDir)}; run pnpm install`,
    );
  }
  if (existsSync(join(installedDir, "src"))) {
    fail(
      `Installed package unexpectedly contains src/ directory: ${relative(repoRoot, installedDir)}`,
    );
  }
  const installedPkg = readJson(join(installedDir, "package.json"));
  if (String(installedPkg.version) !== info.version) {
    fail(
      `Installed package version ${installedPkg.version} does not match tarball ${info.version}`,
    );
  }
  for (const required of REQUIRED_TARBALL_FILES.filter(
    (entry) => entry !== "package.json",
  )) {
    if (!existsSync(join(installedDir, required))) {
      fail(`Installed package missing ${required}`);
    }
  }
  const installedAssetsDir = join(installedDir, "dist", "assets");
  if (!existsSync(installedAssetsDir)) {
    fail("Installed package missing dist/assets directory");
  }
  const installedAssets = readdirSync(installedAssetsDir);
  for (const workerPrefix of REQUIRED_WORKER_PREFIXES) {
    const basenamePrefix = workerPrefix.replace(/^dist\/assets\//, "");
    const found = installedAssets.some(
      (name) => name.startsWith(basenamePrefix) && name.endsWith(".js"),
    );
    if (!found) {
      fail(
        `Installed package missing DedicatedWorker asset ${basenamePrefix}*.js`,
      );
    }
  }

  const checkScript = `
    import assert from "node:assert/strict";
    import { readdirSync } from "node:fs";
    import { join } from "node:path";
    const svgMod = await import("@drawing-board/designer/svg");
    assert.equal(typeof svgMod.viewSchemaToSvg, "function");
    const schema = {
      schemaVersion: 1,
      settings: { background: "#ffffff", grid: { visible: true, size: 10, color: "#e5e7eb", snap: false } },
      elements: [],
      edges: [],
    };
    const svg = svgMod.viewSchemaToSvg(schema);
    assert.ok(typeof svg === "string" && svg.includes("<svg") && svg.includes("</svg>"));
    const rootMod = await import("@drawing-board/designer");
    assert.equal(typeof rootMod.prepareViewSchema, "function");
    assert.equal(typeof rootMod.createEmptyViewSchema, "function");
    assert.equal(rootMod.prepareViewSchema(schema)?.ok, true);
    const v2LayoutPath = import.meta.resolve("@drawing-board/designer/v2-layout");
    assert.ok(v2LayoutPath.endsWith("/dist/v2-layout.js"));
    const assets = readdirSync(join(process.cwd(), "node_modules", "@drawing-board", "designer", "dist", "assets"));
    for (const prefix of ${JSON.stringify(
      REQUIRED_WORKER_PREFIXES.map((prefix) =>
        prefix.replace(/^dist\/assets\//, ""),
      ),
    )}) {
      assert.ok(assets.some((name) => name.startsWith(prefix) && name.endsWith(".js")), "missing worker " + prefix);
    }
  `;
  run(process.execPath, ["--input-type=module", "-e", checkScript], frontendDir, {
    capture: true,
  });
}

function verifyFrontendBuildArtifacts(requireDist) {
  if (!existsSync(frontendDistAssetsDir)) {
    if (!requireDist) return;
    fail(
      `frontend build output missing at ${relative(repoRoot, frontendDistAssetsDir)}; run pnpm build`,
    );
  }
  const builtAssets = readdirSync(frontendDistAssetsDir);
  for (const workerPrefix of REQUIRED_WORKER_PREFIXES) {
    const basenamePrefix = workerPrefix.replace(/^dist\/assets\//, "");
    const found = builtAssets.some(
      (name) => name.startsWith(basenamePrefix) && name.endsWith(".js"),
    );
    if (!found) {
      fail(
        `frontend build output missing emitted DedicatedWorker asset ${basenamePrefix}*.js`,
      );
    }
  }
}

function inspectVendor() {
  if (!existsSync(vendorDir)) {
    fail(`Missing vendor directory: ${relative(repoRoot, vendorDir)}`);
  }
  const tarballs = readdirSync(vendorDir)
    .filter(
      (name) =>
        name.startsWith("drawing-board-designer-") && name.endsWith(".tgz"),
    )
    .sort();
  if (tarballs.length !== 1) {
    fail(
      `Expected exactly 1 drawing-board-designer-*.tgz in frontend/vendor/, found ${tarballs.length}: ${tarballs.join(", ")}`,
    );
  }
  const tarballPath = join(vendorDir, tarballs[0]);
  const info = inspectTarball(tarballPath);
  const expectedFilename = tarballName(info.version);
  if (tarballs[0] !== expectedFilename) {
    fail(
      `Tarball filename ${tarballs[0]} does not match package version ${info.version}`,
    );
  }
  return { tarballName: tarballs[0], info };
}

function runCheck() {
  const vendor = inspectVendor();
  verifyFrontendConfig(vendor.tarballName, vendor.info);
  verifyInstalledPackage(vendor.info);
  verifyFrontendBuildArtifacts(false);
  console.log(
    `[sync-drawing-board-tarball] CHECK PASS: ${vendor.tarballName} (${vendor.info.sizeBytes} bytes, ${vendor.info.fileCount} files, ${vendor.info.workerFiles.length} workers, sha256=${vendor.info.sha256.slice(0, 12)})`,
  );
}

/** @param {string} sourceRepoPath @param {{ noInstall: boolean, skipBuild: boolean }} options */
function runSync(sourceRepoPath, options) {
  const sourceRepo = resolve(sourceRepoPath);
  const sourcePkgPath = join(
    sourceRepo,
    "packages",
    "designer",
    "package.json",
  );
  if (!existsSync(sourcePkgPath)) {
    fail(
      `Source @drawing-board/designer package.json not found at ${sourcePkgPath}`,
    );
  }

  if (!options.skipBuild) {
    console.log(
      `[sync-drawing-board-tarball] building ${PACKAGE_NAME} in ${sourceRepo}...`,
    );
    run("pnpm", ["--filter", PACKAGE_NAME, "build"], sourceRepo);
  }

  const workDir = mkdtempSync(join(tmpdir(), "guta-sync-drawing-board-"));
  try {
    console.log(`[sync-drawing-board-tarball] packing ${PACKAGE_NAME}...`);
    run(
      "pnpm",
      ["--filter", PACKAGE_NAME, "pack", "--pack-destination", workDir],
      sourceRepo,
    );
    const packedName = readdirSync(workDir).find((name) =>
      name.endsWith(".tgz"),
    );
    if (!packedName) {
      fail("pnpm pack did not produce a .tgz archive");
    }
    const packedPath = join(workDir, packedName);
    const info = inspectTarball(packedPath);
    const targetName = tarballName(info.version);
    const targetPath = join(vendorDir, targetName);

    mkdirSync(vendorDir, { recursive: true });
    for (const existing of readdirSync(vendorDir)) {
      if (
        existing.startsWith("drawing-board-designer-") &&
        existing.endsWith(".tgz") &&
        existing !== targetName
      ) {
        rmSync(join(vendorDir, existing));
      }
    }
    copyFileSync(packedPath, targetPath);

    const frontendPkg = readJson(frontendPkgPath);
    const nextDeps = { ...(frontendPkg.dependencies ?? {}) };
    nextDeps[PACKAGE_NAME] = `file:./vendor/${targetName}`;
    frontendPkg.dependencies = Object.fromEntries(
      Object.entries(nextDeps).sort(([a], [b]) => a.localeCompare(b, "en")),
    );
    writeFileSync(frontendPkgPath, `${JSON.stringify(frontendPkg, null, 2)}\n`);

    if (!options.noInstall) {
      console.log("[sync-drawing-board-tarball] updating frontend lockfile/install...");
      run("pnpm", ["install"], frontendDir);
      console.log(
        "[sync-drawing-board-tarball] verifying offline frozen install...",
      );
      run("pnpm", ["install", "--offline", "--frozen-lockfile"], frontendDir);
      console.log("[sync-drawing-board-tarball] verifying frontend build...");
      run("pnpm", ["build"], frontendDir);
    }

    const vendor = inspectVendor();
    verifyFrontendConfig(vendor.tarballName, vendor.info);
    if (!options.noInstall) {
      verifyInstalledPackage(vendor.info);
      verifyFrontendBuildArtifacts(true);
    }

    console.log(
      `[sync-drawing-board-tarball] SYNC PASS: frontend/vendor/${targetName} (${info.sizeBytes} bytes, ${info.fileCount} files, ${info.workerFiles.length} workers, sha256=${info.sha256})`,
    );
  } finally {
    rmSync(workDir, { recursive: true, force: true });
  }
}

const args = process.argv.slice(2);
const isCheck = args.includes("--check");
const noInstall = args.includes("--no-install");
const skipBuild = args.includes("--skip-build");
const positional = args.filter((arg) => !arg.startsWith("--"));

if (isCheck) {
  runCheck();
} else {
  const sourceRepo =
    positional[0] ?? process.env.DRAWING_BOARD_REPO ?? DEFAULT_SOURCE_REPO;
  runSync(sourceRepo, { noInstall, skipBuild });
}
