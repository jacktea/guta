import fs from "node:fs";
import path from "node:path";
import type { Alias } from "vite";

const KDOC_SDK_PACKAGES = [
  "kdoc-markdown",
  "kdoc-tiptap",
  "kdoc-renderer",
  "kdoc-diff",
  "kdoc-editor",
] as const;

export const DEDUPE_PACKAGES = [
  "react",
  "react-dom",
  "@tiptap/core",
  "@tiptap/pm",
  "@tiptap/react",
  "prosemirror-state",
  "prosemirror-view",
  "prosemirror-model",
  "prosemirror-transform",
  "prosemirror-commands",
  "prosemirror-history",
  "prosemirror-keymap",
  "prosemirror-tables",
];

interface PackageExportTarget {
  import?: string;
  default?: string;
  types?: string;
}

interface PackageManifest {
  name?: string;
  exports?: Record<string, string | PackageExportTarget>;
}

export function resolveLocalKdocConfig(localDir: string | undefined): {
  aliases: Alias[];
  exclude: string[];
  allow: string[];
} {
  if (!localDir || !localDir.trim()) {
    return { aliases: [], exclude: [], allow: [] };
  }
  const root = path.resolve(localDir.trim());
  const aliases: Alias[] = [];
  const exclude: string[] = [];

  for (const dirName of KDOC_SDK_PACKAGES) {
    const pkgRoot = path.join(root, "packages", dirName);
    const pkgJsonPath = path.join(pkgRoot, "package.json");
    if (!fs.existsSync(pkgJsonPath)) {
      throw new Error(`Invalid KDOC_LOCAL_DIR: missing ${pkgJsonPath}`);
    }
    const pkgJson = JSON.parse(
      fs.readFileSync(pkgJsonPath, "utf8"),
    ) as PackageManifest;
    if (typeof pkgJson.name !== "string" || !pkgJson.name) {
      throw new Error(`Invalid KDOC_LOCAL_DIR: missing name in ${pkgJsonPath}`);
    }
    const pkgName = pkgJson.name;
    exclude.push(pkgName);

    const entries = Object.entries(pkgJson.exports ?? {}).sort(
      ([a], [b]) => b.length - a.length,
    );
    for (const [subpath, target] of entries) {
      const specifier =
        subpath === "."
          ? pkgName
          : `${pkgName}/${subpath.replace(/^\.\//, "")}`;
      const resolvedRel =
        typeof target === "string"
          ? target
          : (target.import ?? target.default ?? target.types);
      if (typeof resolvedRel !== "string") continue;
      aliases.push({
        find: specifier,
        replacement: path.resolve(pkgRoot, resolvedRel),
      });
    }
  }

  return { aliases, exclude, allow: [root] };
}
