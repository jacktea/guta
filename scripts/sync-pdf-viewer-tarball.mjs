#!/usr/bin/env node
/**
 * Sync and verify the vendored @jacktea/pdf-viewer tarballs.
 *
 * Usage:
 *   node scripts/sync-pdf-viewer-tarball.mjs [pdf-viewer-repo-path] [--no-install] [--skip-build]
 *   node scripts/sync-pdf-viewer-tarball.mjs --check
 *
 * Sync builds the offline tarballs in the upstream pdf-viewer repo, copies
 * @jacktea/pdf-viewer-core and @jacktea/pdf-viewer-component into
 * frontend/vendor/, updates frontend/package.json + pnpm-workspace.yaml, and
 * verifies `pnpm install --offline --frozen-lockfile` + `pnpm build`.
 *
 * Note (first phase does not trigger): upstream
 * packages/core/src/pdf-tools/wasm-url.ts references "./pkg/pdf_tools_bg.wasm"
 * while packages/core/package.json copies the binary to dist/pdf_tools_bg.wasm.
 * See docs/pdf-viewer-vendor.md before enabling pageEditing/watermarks.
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

const DEFAULT_SOURCE_REPO = "/Users/xiaogang/github/jacktea/pdf-viewer";
const CORE_NAME = "@jacktea/pdf-viewer-core";
const COMPONENT_NAME = "@jacktea/pdf-viewer-component";
const REQUIRED_CORE_FILES = [
  "package.json",
  "dist/index.js",
  "dist/index.d.ts",
  "dist/pdf-tools-worker.js",
  "dist/pdf_tools_bg.wasm",
];
const REQUIRED_COMPONENT_FILES = [
  "package.json",
  "dist/index.es.js",
  "dist/index.d.ts",
  "dist/pdf.worker.min.mjs",
  "dist/cmaps/Adobe-GB1-UCS2.bcmap",
  "dist/standard_fonts/LiberationSans-Regular.ttf",
];

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const frontendDir = join(repoRoot, "frontend");
const vendorDir = join(frontendDir, "vendor");
const frontendPkgPath = join(frontendDir, "package.json");
const workspaceConfigPath = join(frontendDir, "pnpm-workspace.yaml");
const lockfilePath = join(frontendDir, "pnpm-lock.yaml");

/** @param {string} message @returns {never} */
function fail(message) {
  console.error(`[sync-pdf-viewer-tarball] FAIL: ${message}`);
  process.exit(1);
}

/**
 * @param {string} command
 * @param {string[]} args
 * @param {string} cwd
 * @param {{ capture?: boolean }} [options]
 */
function run(command, args, cwd, options = {}) {
  const result = spawnSync(command, args, {
    cwd,
    encoding: "utf8",
    stdio: options.capture ? "pipe" : "inherit",
  });
  if (result.error) {
    fail(`${command} ${args.join(" ")} failed: ${result.error.message}`);
  }
  if (result.status !== 0) {
    const details = options.capture
      ? `\n${result.stdout ?? ""}\n${result.stderr ?? ""}`
      : "";
    fail(`${command} ${args.join(" ")} exited with status ${result.status}${details}`);
  }
  return result.stdout ?? "";
}

function readJson(filePath) {
  return JSON.parse(readFileSync(filePath, "utf8"));
}

function tarballName(pkgName, version) {
  return `${pkgName.replace(/^@/, "").replace(/\//g, "-")}-${version}.tgz`;
}

function inspectTarball(tarballPath, { requiredFiles, label }) {
  if (!existsSync(tarballPath)) {
    fail(`${label} tarball not found: ${tarballPath}`);
  }
  const listing = run("tar", ["-tzf", tarballPath], repoRoot, { capture: true });
  const files = listing
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
    .map((entry) => entry.replace(/^\.\//, "").replace(/^package\//, ""))
    .filter((entry) => entry && !entry.endsWith("/"));

  if (files.length === 0) fail(`${label} tarball is empty: ${tarballPath}`);

  for (const raw of files) {
    if (raw === "src" || raw.startsWith("src/") || raw.includes("/src/")) {
      fail(`${label} tarball contains forbidden source path: ${raw}`);
    }
    if (
      raw.endsWith(".ts") &&
      !raw.endsWith(".d.ts") &&
      !raw.endsWith(".d.mts") &&
      !raw.endsWith(".d.cts")
    ) {
      fail(`${label} tarball contains raw TypeScript source file: ${raw}`);
    }
    if (raw !== "package.json" && raw !== "README.md" && !raw.startsWith("dist/")) {
      fail(`${label} tarball contains unexpected file outside dist/: ${raw}`);
    }
  }

  const fileSet = new Set(files);
  for (const required of requiredFiles) {
    if (!fileSet.has(required)) {
      fail(`${label} tarball missing required file: ${required}`);
    }
  }

  const manifestText = run(
    "tar",
    ["-xOzf", tarballPath, "package/package.json"],
    repoRoot,
    { capture: true },
  );
  const manifest = JSON.parse(manifestText);
  if (manifest.name !== label) {
    fail(`${label} tarball package.json name mismatch: got ${manifest.name}`);
  }
  if (!manifest.version) fail(`${label} tarball package.json has no version`);

  return {
    manifest,
    manifestText,
    files,
    version: String(manifest.version),
    sizeBytes: statSync(tarballPath).size,
    sha256: createHash("sha256").update(readFileSync(tarballPath)).digest("hex"),
  };
}

function assertComponentManifest(componentInfo, coreVersion) {
  const dependency = componentInfo.manifest.dependencies?.[CORE_NAME];
  if (dependency !== coreVersion) {
    fail(
      `Component tarball dependency ${CORE_NAME} expected exact version ${coreVersion}, got ${JSON.stringify(dependency)}`,
    );
  }
  if (componentInfo.manifestText.includes("workspace:")) {
    fail("Component tarball package.json still contains workspace protocol");
  }
}

function updateWorkspaceOverrides(coreSpec) {
  const line = `  "${CORE_NAME}": "${coreSpec}"`;
  if (!existsSync(workspaceConfigPath)) {
    writeFileSync(
      workspaceConfigPath,
      `packages:\n  - "."\n\noverrides:\n${line}\n`,
    );
    return;
  }

  const source = readFileSync(workspaceConfigPath, "utf8");
  const overridePattern = new RegExp(
    `^(\\s*["']?${CORE_NAME.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}["']?\\s*:\\s*).*$`,
    "m",
  );
  if (overridePattern.test(source)) {
    writeFileSync(workspaceConfigPath, source.replace(overridePattern, `$1"${coreSpec}"`));
    return;
  }
  if (/^overrides\s*:/m.test(source)) {
    const updated = source.replace(
      /^(overrides\s*:\s*\n)/m,
      `$1${line}\n`,
    );
    writeFileSync(workspaceConfigPath, updated);
    return;
  }
  const prefix = /^packages\s*:/m.test(source) ? "" : `packages:\n  - "."\n\n`;
  writeFileSync(
    workspaceConfigPath,
    `${prefix}${source.replace(/\s*$/, "")}\n\noverrides:\n${line}\n`,
  );
}

function updateFrontendPackageJson(componentSpec, coreSpec) {
  const pkg = readJson(frontendPkgPath);
  const dependencies = {
    ...(pkg.dependencies ?? {}),
    [COMPONENT_NAME]: componentSpec,
    [CORE_NAME]: coreSpec,
  };
  pkg.dependencies = Object.fromEntries(
    Object.entries(dependencies).sort(([a], [b]) => a.localeCompare(b, "en")),
  );
  writeFileSync(frontendPkgPath, `${JSON.stringify(pkg, null, 2)}\n`);
}

function verifyFrontendConfig(componentFilename, coreFilename) {
  const componentSpec = `file:./vendor/${componentFilename}`;
  const coreSpec = `file:./vendor/${coreFilename}`;

  const pkg = readJson(frontendPkgPath);
  const actualComponent = pkg.dependencies?.[COMPONENT_NAME];
  const actualCore = pkg.dependencies?.[CORE_NAME];
  if (actualComponent !== componentSpec) {
    fail(
      `frontend/package.json ${COMPONENT_NAME} expected "${componentSpec}", got ${JSON.stringify(actualComponent)}`,
    );
  }
  if (actualCore !== coreSpec) {
    fail(
      `frontend/package.json ${CORE_NAME} expected "${coreSpec}", got ${JSON.stringify(actualCore)}`,
    );
  }

  if (!existsSync(workspaceConfigPath)) {
    fail("frontend/pnpm-workspace.yaml is missing the local core override");
  }
  const workspaceConfig = readFileSync(workspaceConfigPath, "utf8");
  if (
    !workspaceConfig.includes(CORE_NAME) ||
    !workspaceConfig.includes(`"${coreSpec}"`) ||
    !/^overrides\s*:/m.test(workspaceConfig)
  ) {
    fail(
      `frontend/pnpm-workspace.yaml must override ${CORE_NAME} to "${coreSpec}"`,
    );
  }

  const lockfile = readFileSync(lockfilePath, "utf8");
  const expectedComponentKey = `${COMPONENT_NAME}@file:vendor/${componentFilename}`;
  const expectedCoreKey = `${CORE_NAME}@file:vendor/${coreFilename}`;
  if (!lockfile.includes(expectedComponentKey)) {
    fail(`frontend/pnpm-lock.yaml missing local entry ${expectedComponentKey}`);
  }
  if (!lockfile.includes(expectedCoreKey)) {
    fail(`frontend/pnpm-lock.yaml missing local entry ${expectedCoreKey}`);
  }
  if (!/^overrides:/m.test(lockfile) || !lockfile.includes(CORE_NAME)) {
    fail("frontend/pnpm-lock.yaml missing overrides entry for local core tarball");
  }
}

function verifyInstalledPackages(coreInfo, componentInfo) {
  const installedComponent = join(frontendDir, "node_modules", ...COMPONENT_NAME.split("/"));
  const installedCore = join(frontendDir, "node_modules", ...CORE_NAME.split("/"));
  if (!existsSync(installedComponent) || !existsSync(installedCore)) {
    fail(
      "Installed @jacktea packages missing under frontend/node_modules; run pnpm install (or sync without --no-install)",
    );
  }
  if (existsSync(join(installedComponent, "src"))) {
    fail("Installed component unexpectedly contains src/");
  }
  if (existsSync(join(installedCore, "src"))) {
    fail("Installed core unexpectedly contains src/");
  }
  for (const relativePath of REQUIRED_COMPONENT_FILES.filter((p) => p !== "package.json")) {
    if (!existsSync(join(installedComponent, relativePath))) {
      fail(`Installed component missing ${relativePath}`);
    }
  }
  for (const relativePath of REQUIRED_CORE_FILES.filter((p) => p !== "package.json")) {
    if (!existsSync(join(installedCore, relativePath))) {
      fail(`Installed core missing ${relativePath}`);
    }
  }
  const installedComponentPkg = readJson(join(installedComponent, "package.json"));
  if (installedComponentPkg.version !== componentInfo.version) {
    fail(
      `Installed component version ${installedComponentPkg.version} does not match tarball ${componentInfo.version}`,
    );
  }
  const installedCorePkg = readJson(join(installedCore, "package.json"));
  if (installedCorePkg.version !== coreInfo.version) {
    fail(
      `Installed core version ${installedCorePkg.version} does not match tarball ${coreInfo.version}`,
    );
  }
}

function inspectVendor() {
  if (!existsSync(vendorDir)) {
    fail(`Missing vendor directory: ${relative(repoRoot, vendorDir)}`);
  }
  const tarballs = readdirSync(vendorDir).filter(
    (name) =>
      (name.startsWith("jacktea-pdf-viewer-component-") ||
        name.startsWith("jacktea-pdf-viewer-core-")) &&
      name.endsWith(".tgz"),
  );
  if (tarballs.length !== 2) {
    fail(
      `Expected exactly 2 jacktea-pdf-viewer-*.tgz files in frontend/vendor/, found ${tarballs.length}: ${tarballs.join(", ")}`,
    );
  }

  const componentTarball = tarballs.find((name) =>
    name.startsWith("jacktea-pdf-viewer-component-"),
  );
  const coreTarball = tarballs.find((name) => name.startsWith("jacktea-pdf-viewer-core-"));
  if (!componentTarball || !coreTarball) {
    fail(`Missing component or core tarball in frontend/vendor/: ${tarballs.join(", ")}`);
  }

  const coreInfo = inspectTarball(join(vendorDir, coreTarball), {
    requiredFiles: REQUIRED_CORE_FILES,
    label: CORE_NAME,
  });
  const componentInfo = inspectTarball(join(vendorDir, componentTarball), {
    requiredFiles: REQUIRED_COMPONENT_FILES,
    label: COMPONENT_NAME,
  });

  const expectedComponentFilename = tarballName(COMPONENT_NAME, componentInfo.version);
  const expectedCoreFilename = tarballName(CORE_NAME, coreInfo.version);
  if (componentTarball !== expectedComponentFilename) {
    fail(
      `Component tarball filename ${componentTarball} does not match package version ${componentInfo.version}`,
    );
  }
  if (coreTarball !== expectedCoreFilename) {
    fail(
      `Core tarball filename ${coreTarball} does not match package version ${coreInfo.version}`,
    );
  }
  assertComponentManifest(componentInfo, coreInfo.version);

  return {
    componentTarball,
    coreTarball,
    componentInfo,
    coreInfo,
  };
}

function runCheck() {
  const vendor = inspectVendor();
  verifyFrontendConfig(vendor.componentTarball, vendor.coreTarball);
  verifyInstalledPackages(vendor.coreInfo, vendor.componentInfo);
  console.log(
    `[sync-pdf-viewer-tarball] CHECK PASS: ${vendor.componentTarball} (${vendor.componentInfo.sizeBytes} bytes, ${vendor.componentInfo.files.length} files, sha256=${vendor.componentInfo.sha256.slice(0, 12)}) + ${vendor.coreTarball} (${vendor.coreInfo.sizeBytes} bytes, ${vendor.coreInfo.files.length} files, sha256=${vendor.coreInfo.sha256.slice(0, 12)})`,
  );
}

function runSync(sourceRepoPath, options) {
  const sourceRepo = resolve(sourceRepoPath);
  const packScript = join(sourceRepo, "scripts", "pack-offline-tarballs.mjs");
  if (!existsSync(packScript)) {
    fail(`Upstream offline pack script not found at ${packScript}`);
  }

  const workDir = mkdtempSync(join(tmpdir(), "gota-sync-pdf-viewer-"));
  try {
    console.log(`[sync-pdf-viewer-tarball] packing offline tarballs in ${sourceRepo}...`);
    const packArgs = [packScript, "--out-dir", workDir];
    if (options.skipBuild) packArgs.push("--skip-build");
    run(process.execPath, packArgs, sourceRepo);

    const packedFiles = readdirSync(workDir).filter((name) => name.endsWith(".tgz"));
    const packedComponent = packedFiles.find((name) =>
      name.startsWith("jacktea-pdf-viewer-component-"),
    );
    const packedCore = packedFiles.find((name) => name.startsWith("jacktea-pdf-viewer-core-"));
    if (!packedComponent || !packedCore) {
      fail(`Upstream pack did not produce both tarballs: ${packedFiles.join(", ")}`);
    }

    const coreInfo = inspectTarball(join(workDir, packedCore), {
      requiredFiles: REQUIRED_CORE_FILES,
      label: CORE_NAME,
    });
    const componentInfo = inspectTarball(join(workDir, packedComponent), {
      requiredFiles: REQUIRED_COMPONENT_FILES,
      label: COMPONENT_NAME,
    });
    assertComponentManifest(componentInfo, coreInfo.version);

    const componentFilename = tarballName(COMPONENT_NAME, componentInfo.version);
    const coreFilename = tarballName(CORE_NAME, coreInfo.version);

    mkdirSync(vendorDir, { recursive: true });
    for (const existing of readdirSync(vendorDir)) {
      if (
        (existing.startsWith("jacktea-pdf-viewer-component-") ||
          existing.startsWith("jacktea-pdf-viewer-core-")) &&
        existing.endsWith(".tgz") &&
        existing !== componentFilename &&
        existing !== coreFilename
      ) {
        rmSync(join(vendorDir, existing));
      }
    }
    copyFileSync(join(workDir, packedComponent), join(vendorDir, componentFilename));
    copyFileSync(join(workDir, packedCore), join(vendorDir, coreFilename));

    updateFrontendPackageJson(
      `file:./vendor/${componentFilename}`,
      `file:./vendor/${coreFilename}`,
    );
    updateWorkspaceOverrides(`file:./vendor/${coreFilename}`);

    if (!options.noInstall) {
      console.log("[sync-pdf-viewer-tarball] updating frontend lockfile/install...");
      run("pnpm", ["install"], frontendDir);
      console.log("[sync-pdf-viewer-tarball] verifying offline frozen install...");
      run("pnpm", ["install", "--offline", "--frozen-lockfile"], frontendDir);
      console.log("[sync-pdf-viewer-tarball] verifying frontend build...");
      run("pnpm", ["build"], frontendDir);
    }

    const vendor = inspectVendor();
    verifyFrontendConfig(vendor.componentTarball, vendor.coreTarball);
    if (!options.noInstall) {
      verifyInstalledPackages(vendor.coreInfo, vendor.componentInfo);
    }

    console.log(
      `[sync-pdf-viewer-tarball] SYNC PASS: frontend/vendor/${componentFilename} (${componentInfo.sizeBytes} bytes, sha256=${componentInfo.sha256}) + frontend/vendor/${coreFilename} (${coreInfo.sizeBytes} bytes, sha256=${coreInfo.sha256})`,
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
  const sourceRepo = positional[0] ?? process.env.PDF_VIEWER_REPO ?? DEFAULT_SOURCE_REPO;
  runSync(sourceRepo, { noInstall, skipBuild });
}
