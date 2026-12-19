#!/usr/bin/env node

import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");

const productWords = [/magento/i];

const roots = ["apps/openneko/internal", "apps/web/src", ...packageSources()];

const allowed = [
  /^db\/migrations\/0064[^/]*$/,
  /^db\/migrations\/0180[^/]*$/,
  /^apps\/openneko\/assets\/migrations\/0064[^/]*$/,
  /^apps\/openneko\/assets\/migrations\/0180[^/]*$/,
  /^packages\/db\/src\/schema\.ts$/,
];

const testParts = new Set(["test", "tests", "__tests__", "testdata", "fixtures"]);

function isTestFile(file) {
  const parts = file.split("/");
  if (parts.some((part) => testParts.has(part))) return true;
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

function findings(files, read) {
  const found = [];
  for (const file of files) {
    if (isTestFile(file) || allowed.some((pattern) => pattern.test(file))) continue;
    const lines = read(file).split("\n");
    lines.forEach((line, index) => {
      if (productWords.some((word) => word.test(line))) found.push(`${file}:${index + 1}: ${line.trim().slice(0, 120)}`);
    });
  }
  return found;
}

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
