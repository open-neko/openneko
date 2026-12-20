#!/usr/bin/env node

import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, relative, resolve, sep } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");

const productWords = [/magento/i, /shopify/i, /parallel[-_]search/i, /google[-_ ]?workspace/i, /gmail/i, /slack\.message/i, /resend\.email/i];

const roots = ["apps/openneko", "apps/web/src", "packages/llm/assets", ...packageSources()];

const skipped = [/^apps\/openneko\/assets\/migrations\//];

const allowed = [/^apps\/openneko\/assets\/packs\/builtin\.json$/];

// The lines of the old pack tables of migration 0064.
const allowedLines = {
  "packages/db/src/schema.ts": /^\s*(export const magento_\w+ = pgTable\(|"magento_\w+",?|\w+: (index|uniqueIndex)\("magento_\w+"\)|\.references\(\(\) => magento_\w+\.id)/,
};

function isTestFile(file) {
  const parts = file.split("/");
  if (parts.some((part) => part === "test" || part === "tests" || part === "__tests__")) return true;
  if (file.startsWith("apps/openneko/") && parts.includes("testdata")) return true;
  return /(_test\.go|\.test\.[cm]?[jt]sx?|\.spec\.[cm]?[jt]sx?)$/.test(file);
}

function packageSources() {
  const packages = resolve(repoRoot, "packages");
  if (!existsSync(packages)) return [];
  return readdirSync(packages)
    .map((name) => `packages/${name}/src`)
    .filter((dir) => existsSync(resolve(repoRoot, dir)));
}

function walk(directory, out) {
  for (const name of readdirSync(directory)) {
    if (name === "node_modules" || name.startsWith(".")) continue;
    const full = resolve(directory, name);
    if (statSync(full).isDirectory()) walk(full, out);
    else out.push(relative(repoRoot, full).split(sep).join("/"));
  }
  return out;
}

export function findings(files, read) {
  const found = [];
  for (const file of files) {
    if (isTestFile(file) || skipped.some((pattern) => pattern.test(file)) || allowed.some((pattern) => pattern.test(file))) continue;
    const lines = read(file).split("\n");
    lines.forEach((line, index) => {
      if (allowedLines[file]?.test(line)) return;
      if (productWords.some((word) => word.test(line))) found.push(`${file}:${index + 1}: ${line.trim().slice(0, 120)}`);
    });
  }
  return found;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const files = roots.flatMap((root) => {
    const dir = resolve(repoRoot, root);
    return existsSync(dir) ? walk(dir, []) : [];
  });
  const found = findings(files, (file) => readFileSync(resolve(repoRoot, file), "utf8"));
  if (found.length > 0) {
    console.error("[core-words] Core code names one product. Move these into the pack that needs them:\n");
    for (const line of found) console.error(line);
    process.exit(1);
  }
  console.log(`[core-words] ${files.length} core files checked. No core file names one product.`);
}
