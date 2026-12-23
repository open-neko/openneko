#!/usr/bin/env node
"use strict";

process.env.TZ = "UTC";

const fs = require("node:fs");
const path = require("node:path");
const { Workbook } = require("./lib/workbook.cjs");
const { recalculate } = require("./lib/recalc.cjs");
const refs = require("./lib/refs.cjs");
const { eachRow, largestSheetBytes, readParts } = require("./lib/stream.cjs");

const LARGE_SHEET_BYTES = Number(process.env.XLSX_LARGE_SHEET_BYTES) || 24 << 20;

const USAGE = `Usage:
  xlsx.cjs info <file.xlsx>
  xlsx.cjs read <file.xlsx> [--sheet NAME] [--range A1:F40] [--format markdown|csv|json] [--formulas] [--max-rows N] [--all-sheets]
  xlsx.cjs profile <file.xlsx> [--sheet NAME] [--header-row N] [--key COLUMN[,COLUMN]]
  xlsx.cjs export <file.xlsx> <out.csv> --key COLUMN[,COLUMN] [--sheet NAME] [--header-row N]
  xlsx.cjs create <spec.json|-> <out.xlsx> [--no-recalc]
  xlsx.cjs edit <in.xlsx> <ops.json|-> <out.xlsx> [--no-recalc]
  xlsx.cjs recalc <in.xlsx> [out.xlsx]
  xlsx.cjs check <file.xlsx>`;

function fail(message) {
  process.stderr.write(`xlsx: ${message}\n`);
  process.exit(1);
}

function parseArgs(argv) {
  const positional = [];
  const flags = {};
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (!arg.startsWith("--")) {
      positional.push(arg);
      continue;
    }
    const name = arg.slice(2);
    if (["formulas", "no-recalc", "all-sheets"].includes(name)) flags[name] = true;
    else if (i + 1 < argv.length) flags[name] = argv[++i];
    else fail(`--${name} needs a value`);
  }
  return { positional, flags };
}

function readJson(source) {
  const text = source === "-" ? fs.readFileSync(0, "utf8") : fs.readFileSync(source, "utf8");
  try {
    return JSON.parse(text);
  } catch (error) {
    fail(`${source === "-" ? "stdin" : source} is not valid JSON: ${error.message}`);
  }
}

function checkFile(file) {
  if (!fs.existsSync(file)) fail(`no such file: ${file}`);
  if (/\.(xls|xlsb|ods|csv)$/i.test(file)) fail(`${path.extname(file)} files are not supported; this skill reads and writes .xlsx and .xlsm`);
}

function isLarge(file) {
  return largestSheetBytes(file) > LARGE_SHEET_BYTES;
}

function openBook(file) {
  checkFile(file);
  if (isLarge(file)) fail("this workbook has a sheet too large to load whole. Use `profile` to see its columns and `export --key` to write it as CSV, then analyse the CSV");
  return Workbook.open(new Uint8Array(fs.readFileSync(file)));
}

function largeInfo(file) {
  const parts = readParts(file);
  return {
    sheets: parts.sheets.map((entry) => {
      if (!entry.path || !/worksheets\//.test(entry.path)) return { name: entry.name, kind: "not a worksheet" };
      let rows = 0;
      let columns = 0;
      let last = 0;
      eachRow(file, entry.name, (number, values) => {
        rows++;
        last = number;
        columns = Math.max(columns, values.length);
      });
      return { name: entry.name, state: entry.state, range: rows ? `A1:${refs.cellName(last, Math.max(columns, 1))}` : null, rows: last, columns };
    }),
    date1904: parts.date1904,
    large: "Use `profile` to see the columns, then `export --key COLUMNS` to write a sheet as CSV and test what one row is. `edit`, `recalc` and `check` do not take a sheet of this size.",
  };
}

function largeRead(file, flags, format) {
  if (flags.range) fail("--range is not available for a sheet this large; use `export` and read the CSV");
  const maxRows = flags["max-rows"] ? Number(flags["max-rows"]) : 200;
  const rows = [];
  let width = 0;
  let total = 0;
  const meta = eachRow(file, flags.sheet, (number, values) => {
    total = number;
    if (number > maxRows) return false;
    while (rows.length < number - 1) rows.push([]);
    rows.push(values);
    width = Math.max(width, values.length);
    return true;
  });
  const lines = rows.map((line, r) => Array.from({ length: width }, (_, c) => ({ ref: refs.cellName(r + 1, c + 1), value: line[c] ?? null })));
  const result = { sheet: meta.sheet, range: rows.length ? `A1:${refs.cellName(rows.length, Math.max(width, 1))}` : null, rows: lines };
  let text = render(result, format, false);
  if (total > maxRows) text += format === "json" ? "" : `\n\nShowing the first ${rows.length} rows of a large sheet. Use \`profile\` for every column and \`export\` for every row.`;
  return text;
}

function kindOf(value) {
  if (typeof value === "number") return "number";
  if (typeof value === "boolean") return "boolean";
  return /^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}:\d{2})?$/.test(value) ? "date" : "text";
}

const DISTINCT_CAP = 200_000;

function findHeaderRow(file, flags) {
  let headerRow = flags["header-row"] ? Number(flags["header-row"]) : 0;
  if (flags["header-row"] && !(headerRow >= 1)) fail("--header-row must be a row number, from 1");
  if (headerRow) return headerRow;
  let best = 0;
  eachRow(file, flags.sheet, (number, values) => {
    if (number > 20) return false;
    const filled = values.filter((value) => typeof value === "string" && value !== "").length;
    if (filled > best) {
      best = filled;
      headerRow = number;
    }
    return true;
  });
  return headerRow || 1;
}

function keyNames(flags) {
  return flags.key && flags.key !== true ? String(flags.key).split(",").map((name) => name.trim()).filter(Boolean) : [];
}

function keyIndexesOf(header, wanted, headerRow) {
  return wanted.map((name) => {
    const byName = header.indexOf(name);
    if (byName >= 0) return byName;
    const loose = header.findIndex((title) => title.toLowerCase() === name.toLowerCase());
    if (loose >= 0) return loose;
    if (/^[A-Za-z]{1,3}$/.test(name)) return refs.colToNumber(name.toUpperCase()) - 1;
    fail(`--key: no column named "${name}" in row ${headerRow}. The columns are: ${header.filter(Boolean).join(", ")}`);
    return -1;
  });
}

// keyCheck counts the rows of each key and finds the columns that differ
// inside one key. Those columns show what one row is.
function keyCheck(indexes) {
  const first = new Map();
  const counts = new Map();
  const differs = new Set();
  let capped = false;
  let blank = 0;
  return {
    add(values) {
      if (indexes.every((index) => (values[index] ?? "") === "")) {
        blank++;
        return;
      }
      const key = indexes.map((index) => String(values[index] ?? "")).join("\u0001");
      const seen = counts.get(key);
      if (seen === undefined) {
        counts.set(key, 1);
        if (first.size < DISTINCT_CAP) first.set(key, values);
        else capped = true;
        return;
      }
      counts.set(key, seen + 1);
      const base = first.get(key);
      if (!base) return;
      const width = Math.max(base.length, values.length);
      for (let index = 0; index < width; index++) {
        if (!differs.has(index) && (base[index] ?? null) !== (values[index] ?? null)) differs.add(index);
      }
    },
    result(header, rows) {
      let repeated = 0;
      let most = 0;
      for (const count of counts.values()) {
        if (count > 1) repeated++;
        if (count > most) most = count;
      }
      const columns = indexes.map((index) => header[index] || refs.numberToCol(index + 1));
      const out = { columns, rows, distinct: counts.size, repeated, mostRowsForOneKey: most, oneRowPerKey: repeated === 0 };
      if (blank) out.rowsWithNoKey = blank;
      if (repeated > 0) {
        out.differsInsideAKey = [...differs].sort((a, b) => a - b).map((index) => header[index] || refs.numberToCol(index + 1));
        out.verdict = `One row is NOT one ${columns.join(" + ")}. ${rows - blank} data rows with a key hold ${counts.size} distinct keys, and ${repeated} keys have more than one row. To count this entity, count distinct keys (${counts.size}), not rows. The columns in differsInsideAKey show what one row is. A sum of a column that repeats inside a key counts it more than once.`;
        if (capped) out.verdict += " The list of columns that differ is partial for a sheet this large.";
      } else {
        out.verdict = `One row is one ${columns.join(" + ")}. The count of rows with a key (${rows - blank}) is the count of this entity.`;
      }
      return out;
    },
  };
}

function profile(file, flags) {
  const headerRow = findHeaderRow(file, flags);
  let header = [];
  const columns = [];
  const column = (index) => {
    while (columns.length <= index) columns.push({ filled: 0, kinds: {}, distinct: new Map(), capped: false, min: undefined, max: undefined });
    return columns[index];
  };
  const wanted = keyNames(flags);
  let keyIndexes = [];
  let check = null;
  let rows = 0;
  const meta = eachRow(file, flags.sheet, (number, values) => {
    if (number < headerRow) return true;
    if (number === headerRow) {
      header = values.map((value) => (value === null ? "" : String(value)));
      keyIndexes = keyIndexesOf(header, wanted, headerRow);
      if (keyIndexes.length) check = keyCheck(keyIndexes);
      return true;
    }
    if (!values.some((value) => value !== null && value !== "")) return true;
    rows++;
    values.forEach((value, index) => {
      if (value === null || value === "") return;
      const stats = column(index);
      stats.filled++;
      const kind = kindOf(value);
      stats.kinds[kind] = (stats.kinds[kind] ?? 0) + 1;
      if (kind !== "boolean" && (stats.min === undefined || value < stats.min)) stats.min = value;
      if (kind !== "boolean" && (stats.max === undefined || value > stats.max)) stats.max = value;
      if (stats.distinct.has(value)) stats.distinct.set(value, stats.distinct.get(value) + 1);
      else if (stats.distinct.size < DISTINCT_CAP) stats.distinct.set(value, 1);
      else stats.capped = true;
    });
    if (check) check.add(values);
    return true;
  });
  const width = Math.max(header.length, columns.length);
  const out = {
    sheet: meta.sheet,
    headerRow,
    rows,
    columns: Array.from({ length: width }, (_, index) => {
      const stats = column(index);
      const entry = { column: refs.numberToCol(index + 1), name: header[index] ?? "", filled: stats.filled, distinct: stats.capped ? `over ${DISTINCT_CAP}` : stats.distinct.size, kinds: stats.kinds };
      const numeric = Object.keys(stats.kinds).every((kind) => kind !== "text");
      if (stats.filled && (numeric || stats.distinct.size > 12)) {
        entry.min = stats.min;
        entry.max = stats.max;
      }
      if (stats.distinct.size && stats.distinct.size <= 12) entry.values = Object.fromEntries([...stats.distinct.entries()].sort((a, b) => b[1] - a[1]));
      else if (stats.filled) entry.examples = [...stats.distinct.keys()].slice(0, 3).map((value) => (typeof value === "string" && value.length > 60 ? `${value.slice(0, 60)}…` : value));
      return entry;
    }),
  };
  if (check) out.key = check.result(header, rows);
  out.note = rows && out.columns.some((entry) => entry.distinct === rows)
    ? "A column with distinct equal to rows can identify one row. Other columns repeat."
    : "No column is distinct on every row, so one row is not one entity of any single column. Run profile again with --key on the columns that identify what you count, and count distinct keys, not rows.";
  return out;
}

const KEY_HELP = "export needs --key: the columns that identify the thing you will count, for example --key CUSTOMER_ID or --key MEMBER,DATE. It tests whether rows repeat for that key. Run `profile` first to see the columns. Give --key none only when you will not count or sum the rows.";

function exportCsv(file, out, flags) {
  const wanted = keyNames(flags);
  if (!wanted.length) fail(KEY_HELP);
  const untested = wanted.length === 1 && wanted[0].toLowerCase() === "none";
  const headerRow = findHeaderRow(file, flags);
  let header = [];
  let check = null;
  let dataRows = 0;
  const fd = fs.openSync(out, "w");
  let rows = 0;
  let width = 0;
  let expected = 1;
  let pending = [];
  const flush = () => {
    if (pending.length) fs.writeSync(fd, `${pending.join("\n")}\n`);
    pending = [];
  };
  let meta;
  try {
    meta = eachRow(file, flags.sheet, (number, values) => {
      for (; expected < number; expected++) pending.push("");
      expected = number + 1;
      pending.push(values.map(csvField).join(","));
      rows = number;
      width = Math.max(width, values.length);
      if (pending.length >= 2000) flush();
      if (number === headerRow) {
        header = values.map((value) => (value === null ? "" : String(value)));
        if (!untested) check = keyCheck(keyIndexesOf(header, wanted, headerRow));
      } else if (number > headerRow && values.some((value) => value !== null && value !== "")) {
        dataRows++;
        if (check) check.add(values);
      }
      return true;
    });
    flush();
  } finally {
    fs.closeSync(fd);
  }
  const result = { sheet: meta.sheet, out, rows, columns: width, headerRow, dataRows, note: `Row N of the CSV is row N of the sheet, so the header is on line ${headerRow}. Dates are YYYY-MM-DD.` };
  if (check) result.key = check.result(header, dataRows);
  else result.key = { tested: false, verdict: "No key was tested, so the row count is not a count of any entity. Do not report a count or a sum from these rows. Run export again with --key first." };
  return result;
}

function writeBlock(sheet, start, rows) {
  if (!Array.isArray(rows)) throw new Error("rows must be a list of lists");
  const origin = refs.parseCell(start ?? "A1");
  rows.forEach((row, r) => {
    if (!Array.isArray(row)) throw new Error(`row ${r + 1} must be a list`);
    row.forEach((value, c) => {
      if (value === undefined) return;
      sheet.set(refs.cellName(origin.row + r, origin.col + c), value);
    });
  });
}

function forRange(range, fn) {
  const { from, to } = refs.parseRange(range);
  if ((to.row - from.row + 1) * (to.col - from.col + 1) > 1_000_000) throw new Error(`range ${range} is too large to style cell by cell`);
  for (let row = from.row; row <= to.row; row++) for (let col = from.col; col <= to.col; col++) fn(refs.cellName(row, col));
}

function applyOp(book, op, index) {
  const where = `op ${index + 1} (${op?.op ?? "?"})`;
  try {
    switch (op?.op) {
      case "set": {
        const { op: _op, sheet, cell, ...spec } = op;
        if (!cell) throw new Error("needs cell");
        book.sheet(sheet).set(cell, spec);
        break;
      }
      case "rows":
        writeBlock(book.sheet(op.sheet), op.start, op.rows);
        break;
      case "append": {
        const sheet = book.sheet(op.sheet);
        const extent = sheet.extent();
        writeBlock(sheet, refs.cellName(extent ? extent.to.row + 1 : 1, 1), op.rows);
        break;
      }
      case "style": {
        const sheet = book.sheet(op.sheet);
        forRange(op.range, (ref) => sheet.set(ref, { style: op.style }));
        break;
      }
      case "addSheet":
        book.addSheet(op.name);
        break;
      case "renameSheet":
        book.renameSheet(op.from, op.to);
        break;
      case "deleteSheet":
        book.deleteSheet(op.name);
        break;
      case "columns": {
        const sheet = book.sheet(op.sheet);
        for (const [letter, width] of Object.entries(op.widths ?? {})) {
          if (!(Number(width) > 0 && Number(width) <= 255)) throw new Error(`column ${letter}: width must be between 0 and 255`);
          sheet.setColumnWidth(refs.colToNumber(letter), Number(width));
        }
        break;
      }
      case "freeze":
        book.sheet(op.sheet).freeze(op.cell);
        break;
      case "merge":
        book.sheet(op.sheet).merge(op.range);
        break;
      case "name":
        book.defineName(op.name, op.ref, op.scope);
        break;
      default:
        throw new Error("unknown op; use set, rows, append, style, addSheet, renameSheet, deleteSheet, columns, freeze, merge or name");
    }
  } catch (error) {
    throw new Error(`${where}: ${error.message}`);
  }
}

function sheetOps(spec) {
  const ops = [{ op: "addSheet", name: spec.name }];
  if (spec.rows) ops.push({ op: "rows", sheet: spec.name, start: spec.start, rows: spec.rows });
  if (spec.columns) ops.push({ op: "columns", sheet: spec.name, widths: spec.columns });
  if (spec.freeze) ops.push({ op: "freeze", sheet: spec.name, cell: spec.freeze });
  for (const range of spec.merge ?? []) ops.push({ op: "merge", sheet: spec.name, range });
  for (const entry of spec.styles ?? []) ops.push({ op: "style", sheet: spec.name, range: entry.range, style: entry.style });
  return ops;
}

function finish(book, out, flags) {
  const summary = { file: out, sheets: book.sheetNames() };
  if (!flags["no-recalc"]) Object.assign(summary, recalculate(book));
  const tmp = `${out}.tmp-${process.pid}`;
  fs.writeFileSync(tmp, book.bytes());
  fs.renameSync(tmp, out);
  return summary;
}

function displayValue(cell, withFormulas, forText) {
  if (withFormulas && cell.formula !== undefined) return `=${cell.formula}`;
  if (cell.value === null) return forText ? "" : null;
  return cell.value;
}

function readSheet(book, sheetName, flags) {
  const sheet = book.sheet(sheetName);
  const extent = flags.range ? refs.parseRange(flags.range) : sheet.extent();
  if (!extent) return { sheet: sheet.name, range: null, rows: [] };
  const used = sheet.extent();
  const to = {
    row: Math.min(extent.to.row, used ? used.to.row : extent.from.row),
    col: Math.min(extent.to.col, used ? used.to.col : extent.from.col),
  };
  const maxRows = flags["max-rows"] ? Number(flags["max-rows"]) : 200;
  const lastRow = Math.min(to.row, extent.from.row + maxRows - 1);
  const rows = [];
  for (let row = extent.from.row; row <= lastRow; row++) {
    const line = [];
    for (let col = extent.from.col; col <= to.col; col++) {
      line.push(sheet.cell(refs.cellName(row, col)));
    }
    rows.push(line);
  }
  return {
    sheet: sheet.name,
    range: refs.rangeName({ from: extent.from, to: { row: lastRow, col: to.col } }),
    truncated: lastRow < to.row ? { shown: lastRow - extent.from.row + 1, total: to.row - extent.from.row + 1 } : undefined,
    rows,
  };
}

function csvField(value) {
  const text = value === null || value === undefined ? "" : String(value);
  return /[",\n\r]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
}

function render(result, format, withFormulas) {
  const values = result.rows.map((line) => line.map((cell) => displayValue(cell, withFormulas, format !== "json")));
  if (format === "json") {
    const out = { sheet: result.sheet, range: result.range, rows: values };
    if (withFormulas) {
      out.formulas = {};
      for (const line of result.rows) for (const cell of line) if (cell.formula !== undefined) out.formulas[cell.ref] = { formula: `=${cell.formula}`, value: cell.value };
    }
    if (result.truncated) out.truncated = result.truncated;
    return JSON.stringify(out, null, 2);
  }
  if (format === "csv") return values.map((line) => line.map(csvField).join(",")).join("\n");
  const firstCol = result.range ? refs.parseRange(result.range).from.col : 1;
  const firstRow = result.range ? refs.parseRange(result.range).from.row : 1;
  const width = values[0]?.length ?? 0;
  const header = ["", ...Array.from({ length: width }, (_, i) => refs.numberToCol(firstCol + i))];
  const cell = (value) => String(value ?? "").replace(/\|/g, "\\|").replace(/\n/g, " ");
  const lines = [`### ${result.sheet} (${result.range ?? "empty"})`, "", `| ${header.join(" | ")} |`, `|${header.map(() => "---").join("|")}|`];
  values.forEach((line, i) => lines.push(`| ${firstRow + i} | ${line.map(cell).join(" | ")} |`));
  if (result.truncated) lines.push("", `Showing ${result.truncated.shown} of ${result.truncated.total} rows. Use --range or --max-rows for more.`);
  return lines.join("\n");
}

function info(book) {
  return {
    sheets: book.sheetInfos().map((entry) => {
      if (!entry.worksheet) return { name: entry.name, kind: "not a worksheet" };
      const sheet = book.sheet(entry.name);
      const extent = sheet.extent();
      let formulas = 0;
      for (const ref of sheet.cells.keys()) if (sheet.cell(ref).formula !== undefined) formulas++;
      return { name: entry.name, state: entry.state, range: extent ? refs.rangeName(extent) : null, rows: extent ? extent.to.row - extent.from.row + 1 : 0, columns: extent ? extent.to.col - extent.from.col + 1 : 0, formulas };
    }),
    names: book.definedNames(),
    date1904: book.date1904,
  };
}

function main() {
  const [command, ...rest] = process.argv.slice(2);
  const { positional, flags } = parseArgs(rest);
  if (!command || command === "help" || command === "--help") {
    process.stdout.write(`${USAGE}\n`);
    return;
  }
  switch (command) {
    case "info": {
      if (positional.length !== 1) fail(USAGE);
      checkFile(positional[0]);
      const result = isLarge(positional[0]) ? largeInfo(positional[0]) : info(openBook(positional[0]));
      process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
      return;
    }
    case "profile": {
      if (positional.length !== 1) fail(USAGE);
      checkFile(positional[0]);
      process.stdout.write(`${JSON.stringify(profile(positional[0], flags), null, 2)}\n`);
      return;
    }
    case "export": {
      if (positional.length !== 2) fail(USAGE);
      checkFile(positional[0]);
      process.stdout.write(`${JSON.stringify(exportCsv(positional[0], positional[1], flags), null, 2)}\n`);
      return;
    }
    case "read": {
      if (positional.length !== 1) fail(USAGE);
      const format = flags.format ?? "markdown";
      if (!["markdown", "csv", "json"].includes(format)) fail("--format must be markdown, csv or json");
      checkFile(positional[0]);
      if (isLarge(positional[0])) {
        process.stdout.write(`${largeRead(positional[0], flags, format)}\n`);
        return;
      }
      const book = openBook(positional[0]);
      const names = flags["all-sheets"] ? book.sheetNames() : [flags.sheet];
      const parts = names.map((name) => render(readSheet(book, name, flags), format, Boolean(flags.formulas)));
      process.stdout.write(`${parts.join(format === "json" ? "\n" : "\n\n")}\n`);
      return;
    }
    case "create": {
      if (positional.length !== 2) fail(USAGE);
      const spec = readJson(positional[0]);
      if (!Array.isArray(spec.sheets) || !spec.sheets.length) fail("the spec needs a sheets list with at least one sheet");
      const book = Workbook.blank();
      const ops = [...spec.sheets.flatMap(sheetOps), ...(spec.names ?? []).map((entry) => ({ op: "name", ...entry })), ...(spec.ops ?? [])];
      ops.forEach((op, i) => applyOp(book, op, i));
      process.stdout.write(`${JSON.stringify(finish(book, positional[1], flags), null, 2)}\n`);
      return;
    }
    case "edit": {
      if (positional.length !== 3) fail(USAGE);
      const book = openBook(positional[0]);
      const input = readJson(positional[1]);
      const ops = Array.isArray(input) ? input : input.ops;
      if (!Array.isArray(ops)) fail("ops must be a list, or an object with an ops list");
      ops.forEach((op, i) => applyOp(book, op, i));
      process.stdout.write(`${JSON.stringify(finish(book, positional[2], flags), null, 2)}\n`);
      return;
    }
    case "recalc": {
      if (positional.length < 1 || positional.length > 2) fail(USAGE);
      const book = openBook(positional[0]);
      process.stdout.write(`${JSON.stringify(finish(book, positional[1] ?? positional[0], {}), null, 2)}\n`);
      return;
    }
    case "check": {
      if (positional.length !== 1) fail(USAGE);
      const result = recalculate(openBook(positional[0]), { write: false });
      process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
      return;
    }
    default:
      fail(`unknown command "${command}"\n${USAGE}`);
  }
}

try {
  main();
} catch (error) {
  fail(error.message);
}
