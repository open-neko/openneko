#!/usr/bin/env node

import { existsSync, readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { dirname, relative, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const webSource = resolve(repoRoot, "apps/web/src");
const styleDir = "apps/web/src/app/styles/";
const canonicalUi = "apps/web/src/components/ui/";
const tokensCss = `${styleDir}_tokens.css`;
export const baselinePath = resolve(repoRoot, "scripts/web-design-system-baseline.json");

export const guidance = {
  "shared-control":
    "Use the matching component in @/components/ui. A genuinely unique interaction needs data-ui-bespoke-reason and review evidence.",
  "page-local-control-style": "Move control styling into an existing or new shared UI primitive.",
  "hard-coded-color":
    "Use an existing semantic color token. Add a token centrally when the design system genuinely needs a new role.",
  "bespoke-status-pill": "Use the shared Badge component for compact status.",
  "menu-item-icon":
    "Give each MenuItem a lucide icon (aria-hidden, strokeWidth={1.9}) and a named action of two or more words.",
  "alert-box": "Use Alert from @/components/ui/alert for an error, warning or notice box.",
  "title-tooltip": "Use Tooltip from @/components/ui/tooltip. IconButton shows its label as a tooltip.",
  "browser-dialog": "Use confirmDialog for a confirmation. Use a toast or Alert for a message.",
  "raw-element": "Use Field for a label, Table for a table and PageHeading for a page title.",
  "clickable-element": "Use Button, ButtonLink or Link for an element that takes a click.",
  "inline-style": "Put fixed colours, sizes and spaces in a class with tokens, not in style={{}}.",
  "css-raw-value": "Use the radius, shadow, font-size and font-weight tokens in _tokens.css.",
  "css-raw-color": "Use a colour token from _tokens.css. Raw rgb(), hsl() and hex values live only there.",
  "css-hand-card": "Use Card, or an existing family panel, for a box with a border, a radius and a background.",
};

function walk(directory) {
  return readdirSync(directory).flatMap((entry) => {
    const path = resolve(directory, entry);
    return statSync(path).isDirectory() ? walk(path) : [path];
  });
}

function lineAt(source, offset) {
  return source.slice(0, offset).split("\n").length;
}

function jsxTags(source) {
  const tags = [];
  const opener = /<([A-Za-z][\w.]*)/g;
  for (const match of source.matchAll(opener)) {
    const previous = source.slice(0, match.index).trimEnd().slice(-1);
    if (previous && !"({}>?:&|,=;[".includes(previous) && !/\breturn$/.test(source.slice(0, match.index).trimEnd())) continue;
    let depth = 0;
    let quote = null;
    let index = match.index + match[0].length;
    for (; index < source.length; index += 1) {
      const char = source[index];
      if (quote) {
        if (char === "\\") index += 1;
        else if (char === quote) quote = null;
        continue;
      }
      if (char === '"' || char === "'" || char === "`") quote = char;
      else if (char === "{") depth += 1;
      else if (char === "}") depth -= 1;
      else if (char === ">" && depth === 0) break;
    }
    const attrs = source.slice(match.index + match[0].length, index);
    tags.push({
      name: match[1],
      index: match.index,
      end: index + 1,
      attrs,
      selfClosing: attrs.trimEnd().endsWith("/"),
    });
  }
  return tags;
}

function topLevelAttrs(attrs) {
  let depth = 0;
  let quote = null;
  let out = "";
  for (let index = 0; index < attrs.length; index += 1) {
    const char = attrs[index];
    if (quote) {
      if (char === quote) quote = null;
      continue;
    }
    if (depth === 0 && (char === '"' || char === "'")) {
      quote = char;
      out += " ";
      continue;
    }
    if (char === "{") depth += 1;
    else if (char === "}") depth -= 1;
    else if (depth === 0) out += char;
  }
  return out;
}

const intrinsic = (name) => /^[a-z]/.test(name);
const tooltipHosts = new Set(["Button", "IconButton", "ButtonLink", "Link", "Badge"]);
const titleExempt = new Set(["iframe", "svg", "abbr"]);
const clickControls = new Set(["button", "a", "input", "select", "textarea", "summary", "option"]);
const rawElementAllowed = { h1: new Set(["apps/web/src/components/PageHeading.tsx"]) };
const styleKeys = /^(color|background\w*|fill|stroke|border\w*|margin\w*|padding\w*|gap|rowGap|columnGap|width|height|minWidth|maxWidth|minHeight|maxHeight|top|left|right|bottom|inset|fontSize|fontWeight|lineHeight|letterSpacing|boxShadow|outline\w*)$/;

export function inspectTsx(file, source) {
  if (!file.endsWith(".tsx") || file.startsWith(canonicalUi)) return [];
  const violations = [];
  const add = (rule, index, excerpt) =>
    violations.push({ file, line: lineAt(source, index), rule, excerpt: excerpt.replace(/\s+/g, " ").trim().slice(0, 140) });

  for (const match of source.matchAll(/<(button|input|select|textarea|details|summary)\b[\s\S]*?>/g)) {
    if (/data-ui-bespoke-reason\s*=\s*["'][^"']+["']/.test(match[0])) continue;
    add("shared-control", match.index, match[0]);
  }
  for (const match of source.matchAll(/\bconst\s+[A-Z0-9_]*(?:INPUT|LABEL|FIELD|HELP|BUTTON|CHECKBOX)[A-Z0-9_]*\s*=/g)) {
    add("page-local-control-style", match.index, match[0]);
  }
  for (const match of source.matchAll(/#[0-9a-fA-F]{3,8}\b|(?:rgb|hsl)a?\s*\(/g)) {
    add("hard-coded-color", match.index, match[0]);
  }
  for (const match of source.matchAll(/<(?:span|div)\b[^>]*className\s*=\s*["'][^"']*rounded-full[^"']*(?:uppercase|tracking-)[^"']*["'][^>]*>/g)) {
    add("bespoke-status-pill", match.index, match[0]);
  }
  for (const match of source.matchAll(/(["'`])([^"'`]*\bbg-(?:danger|warn|watch|success)-soft\b[^"'`]*)\1/g)) {
    const classes = match[2].split(/\s+/);
    const boxed =
      classes.some((name) => /^rounded(?!-full$)/.test(name)) &&
      classes.some((name) => /^px-/.test(name)) &&
      classes.some((name) => /^py-/.test(name));
    if (boxed) add("alert-box", match.index, match[0]);
  }
  for (const match of source.matchAll(/(?<![\w.])(?:window\.)?(confirm|alert|prompt)\(/g)) {
    add("browser-dialog", match.index, match[0]);
  }

  const tags = jsxTags(source);
  for (const tag of tags) {
    const attrs = topLevelAttrs(tag.attrs);
    const opening = `<${tag.name}${tag.attrs}>`;
    if (/(^|\s)title=/.test(attrs) && ((intrinsic(tag.name) && !titleExempt.has(tag.name)) || tooltipHosts.has(tag.name))) {
      add("title-tooltip", tag.index, opening);
    }
    if (["label", "table", "h1"].includes(tag.name) && !rawElementAllowed[tag.name]?.has(file)) {
      add("raw-element", tag.index, opening);
    }
    if (intrinsic(tag.name) && !clickControls.has(tag.name) && /(^|\s)onClick=/.test(attrs)) {
      add("clickable-element", tag.index, opening);
    }
    if (tag.name === "MenuItem" && !tag.selfClosing) {
      const close = source.indexOf("</MenuItem>", tag.end);
      const body = close === -1 ? "" : source.slice(tag.end, close);
      const text = body.replace(/<[^>]*>/g, " ").trim();
      const named = text.includes("{") || text.split(/\s+/).filter(Boolean).length >= 2;
      const hasIcon = /<[A-Z]\w*\b[^>]*aria-hidden/.test(body);
      if (!hasIcon || !named) add("menu-item-icon", tag.index, opening + body);
    }
  }
  for (const match of source.matchAll(/style=\{\{([\s\S]*?)\}\}/g)) {
    const literal = [...match[1].matchAll(/(\w+)\s*:\s*(-?\d[\d.]*|"[^"]*"|'[^']*')\s*(?=,|$)/g)].some(
      ([, key, value]) => styleKeys.test(key) && !/^["']var\(--[\w-]+\)["']$/.test(value),
    );
    if (literal) add("inline-style", match.index, match[0]);
  }
  return violations;
}

function stripCssComments(source) {
  return source.replace(/\/\*[\s\S]*?\*\//g, (comment) => comment.replace(/[^\n]/g, " "));
}

const onlyTokens = (value) =>
  value
    .replace(/var\(--[\w-]+\)/g, "")
    .replace(/(^|[\s,])0(?=$|[\s,])/g, "$1")
    .replace(/[\s,]|!important/g, "") === "";

export function inspectCss(file, source) {
  if (!file.startsWith(styleDir) || !file.endsWith(".css") || file === tokensCss) return [];
  const css = stripCssComments(source);
  const violations = [];
  const add = (rule, index, excerpt) =>
    violations.push({ file, line: lineAt(css, index), rule, excerpt: excerpt.replace(/\s+/g, " ").trim().slice(0, 140) });

  for (const match of css.matchAll(/(?<![\w-])(border(?:-[a-z]+)*-radius|box-shadow|font-size|font-weight)\s*:\s*([^;{}]+)/g)) {
    const [, property, raw] = match;
    const value = raw.trim();
    if (/^(inherit|initial|unset|none|0|0px)(\s*!important)?$/.test(value)) continue;
    let rawValue;
    if (property.endsWith("radius")) rawValue = !onlyTokens(value) && !/^50%$/.test(value);
    else if (property === "box-shadow") rawValue = !onlyTokens(value);
    else if (property === "font-size") rawValue = /\d(px|rem)\b/.test(value.replace(/var\([^)]*\)/g, ""));
    else rawValue = /^\d+/.test(value) || /^(bold|bolder|lighter|normal)\b/.test(value);
    if (rawValue) add("css-raw-value", match.index, match[0]);
  }
  for (const match of css.matchAll(/#[0-9a-fA-F]{3,8}\b|\b(?:rgb|hsl)a?\s*\(/g)) {
    add("css-raw-color", match.index, match[0]);
  }
  for (const match of css.matchAll(/([^{}]*)\{([^{}]*)\}/g)) {
    const body = match[2];
    const border = /(?:^|[;\s])border\s*:(?!\s*(?:none|0)\s*(?:;|$))[^;]+/.test(body);
    if (border && /border-radius\s*:/.test(body) && /background(?:-color)?\s*:/.test(body)) {
      add("css-hand-card", match.index + match[1].length - match[1].trimStart().length, match[1]);
    }
  }
  return violations;
}

export function inspect(file, source) {
  return file.endsWith(".css") ? inspectCss(file, source) : inspectTsx(file, source);
}

export function countViolations(violations) {
  const counts = {};
  for (const { file, rule } of violations) {
    counts[file] ??= {};
    counts[file][rule] = (counts[file][rule] ?? 0) + 1;
  }
  return counts;
}

export function compareToBaseline(counts, baseline, files) {
  const increases = [];
  const decreases = [];
  for (const file of files) {
    const rules = new Set([...Object.keys(counts[file] ?? {}), ...Object.keys(baseline[file] ?? {})]);
    for (const rule of rules) {
      const now = counts[file]?.[rule] ?? 0;
      const allowed = baseline[file]?.[rule] ?? 0;
      if (now > allowed) increases.push({ file, rule, now, allowed });
      else if (now < allowed) decreases.push({ file, rule, now, allowed });
    }
  }
  return { increases, decreases };
}

export function sortedCounts(counts) {
  return Object.fromEntries(
    Object.keys(counts)
      .sort()
      .filter((file) => Object.keys(counts[file]).length > 0)
      .map((file) => [file, Object.fromEntries(Object.keys(counts[file]).sort().map((rule) => [rule, counts[file][rule]]))]),
  );
}

function allFiles() {
  return walk(webSource)
    .map((path) => relative(repoRoot, path))
    .filter((file) => file.endsWith(".tsx") || (file.startsWith(styleDir) && file.endsWith(".css")));
}

function main(argv) {
  const fileArgument = argv.find((argument) => argument.startsWith("--files="));
  const update = argv.includes("--update-baseline");
  const files = fileArgument
    ? fileArgument.slice("--files=".length).split(",").filter(Boolean)
    : allFiles();
  const violations = files.flatMap((file) => {
    const absolute = resolve(repoRoot, file);
    return existsSync(absolute) ? inspect(file, readFileSync(absolute, "utf8")) : [];
  });
  const counts = countViolations(violations);
  const firstBaseline = !existsSync(baselinePath);
  const baseline = firstBaseline ? {} : JSON.parse(readFileSync(baselinePath, "utf8"));
  const scope = fileArgument ? files : [...new Set([...files, ...Object.keys(baseline)])];
  const { increases, decreases } = compareToBaseline(counts, baseline, scope);

  if (increases.length > 0 && !(update && firstBaseline)) {
    console.error("[design-system] UI drift detected. These counts went up against the baseline:\n");
    for (const { file, rule, now, allowed } of increases) {
      console.error(`${file} [${rule}] ${now} (baseline ${allowed})`);
      console.error(`  ${guidance[rule]}`);
      for (const violation of violations.filter((item) => item.file === file && item.rule === rule)) {
        console.error(`  ${violation.file}:${violation.line} ${violation.excerpt}`);
      }
    }
    if (update) console.error("\n[design-system] The baseline was not changed. Fix the new findings first.");
    return 1;
  }

  if (update) {
    if (fileArgument) {
      console.error("[design-system] Run --update-baseline without --files so the baseline covers every file.");
      return 1;
    }
    writeFileSync(baselinePath, `${JSON.stringify(sortedCounts(counts), null, 2)}\n`);
    const total = Object.values(counts).reduce((sum, rules) => sum + Object.values(rules).reduce((a, b) => a + b, 0), 0);
    console.log(`[design-system] Baseline updated: ${total} known findings in ${Object.keys(counts).length} files.`);
    return 0;
  }

  if (decreases.length > 0) {
    console.log("[design-system] Some counts went down. Lock the gain: run `pnpm ui:check --update-baseline` and commit the baseline.");
    for (const { file, rule, now, allowed } of decreases) console.log(`  ${file} [${rule}] ${allowed} -> ${now}`);
  }
  console.log(`[design-system] ${files.length} UI files checked. No count went up against the baseline.`);
  return 0;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  process.exit(main(process.argv.slice(2)));
}
