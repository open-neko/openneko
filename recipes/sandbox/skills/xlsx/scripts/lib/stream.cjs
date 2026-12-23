"use strict";

const fs = require("node:fs");
const { Unzip, UnzipInflate, strFromU8 } = require("fflate");
const { isDateFormat } = require("./styles.cjs");
const refs = require("./refs.cjs");

const CHUNK = 1 << 20;
const BUILT_IN_DATE_FORMATS = new Set([14, 15, 16, 17, 18, 19, 20, 21, 22, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 45, 46, 47, 50, 51, 52, 53, 54, 55, 56, 57, 58]);

function unescapeXml(text) {
  if (!text.includes("&")) return text;
  return text.replace(/&(#x[0-9a-fA-F]+|#\d+|amp|lt|gt|quot|apos);/g, (_, code) => {
    if (code === "amp") return "&";
    if (code === "lt") return "<";
    if (code === "gt") return ">";
    if (code === "quot") return '"';
    if (code === "apos") return "'";
    return String.fromCodePoint(code[1] === "x" ? parseInt(code.slice(2), 16) : Number(code.slice(1)));
  });
}

function attr(tag, name) {
  const match = new RegExp(`(?:^|\\s)${name}="([^"]*)"`).exec(tag);
  return match ? unescapeXml(match[1]) : undefined;
}

function walkZip(file, pick) {
  const fd = fs.openSync(file, "r");
  try {
    const unzip = new Unzip();
    unzip.register(UnzipInflate);
    unzip.onfile = (entry) => {
      const sink = pick(entry);
      if (!sink) return;
      entry.ondata = (error, data, final) => {
        if (error) throw error;
        sink(data, final);
      };
      entry.start();
    };
    const buffer = Buffer.allocUnsafe(CHUNK);
    for (;;) {
      const read = fs.readSync(fd, buffer, 0, CHUNK, null);
      if (read === 0) break;
      unzip.push(new Uint8Array(buffer.subarray(0, read)), false);
    }
    unzip.push(new Uint8Array(0), true);
  } finally {
    fs.closeSync(fd);
  }
}

function sharedStringSink(strings) {
  const decoder = new TextDecoder("utf-8");
  let pending = "";
  return (data, final) => {
    pending += decoder.decode(data, { stream: !final });
    const parts = pending.split("</si>");
    pending = parts.pop();
    for (const part of parts) {
      const start = part.lastIndexOf("<si");
      strings.push(start < 0 ? "" : richText(part.slice(start)));
    }
  };
}

function richText(xml) {
  const plain = xml.replace(/<rPh\b[\s\S]*?<\/rPh>/g, "");
  let out = "";
  for (const match of plain.matchAll(/<t\b[^>]*>([\s\S]*?)<\/t>/g)) out += match[1];
  return unescapeXml(out);
}

function readParts(file) {
  const small = {};
  const sizes = {};
  const strings = [];
  walkZip(file, (entry) => {
    sizes[entry.name] = entry.originalSize;
    if (entry.name === "xl/sharedStrings.xml") return sharedStringSink(strings);
    if (!["xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/styles.xml"].includes(entry.name)) return null;
    const chunks = [];
    return (data, final) => {
      chunks.push(data);
      if (final) small[entry.name] = strFromU8(Buffer.concat(chunks));
    };
  });
  if (!small["xl/workbook.xml"]) throw new Error("not an Excel workbook: xl/workbook.xml is missing");
  const targets = {};
  for (const match of (small["xl/_rels/workbook.xml.rels"] ?? "").matchAll(/<Relationship\b[^>]*>/g)) {
    const target = attr(match[0], "Target") ?? "";
    targets[attr(match[0], "Id")] = target.startsWith("/") ? target.slice(1) : `xl/${target}`;
  }
  const sheets = [];
  for (const match of small["xl/workbook.xml"].matchAll(/<sheet\b[^>]*>/g)) {
    const path = targets[attr(match[0], "r:id")];
    sheets.push({ name: attr(match[0], "name"), state: attr(match[0], "state") ?? "visible", path, bytes: sizes[path] ?? 0 });
  }
  const pr = /<workbookPr\b[^>]*>/.exec(small["xl/workbook.xml"]);
  const date1904 = pr ? ["1", "true"].includes(attr(pr[0], "date1904")) : false;
  return { sheets, strings, date1904, dateStyles: dateStyles(small["xl/styles.xml"] ?? "") };
}

function dateStyles(xml) {
  const custom = new Map();
  for (const match of xml.matchAll(/<numFmt\b[^>]*>/g)) custom.set(Number(attr(match[0], "numFmtId")), attr(match[0], "formatCode") ?? "");
  const block = /<cellXfs\b[^>]*>([\s\S]*?)<\/cellXfs>/.exec(xml);
  const out = [];
  if (!block) return out;
  for (const match of block[1].matchAll(/<xf\b[^>]*>/g)) {
    const id = Number(attr(match[0], "numFmtId") ?? 0);
    out.push(custom.has(id) ? isDateFormat(custom.get(id)) : BUILT_IN_DATE_FORMATS.has(id));
  }
  return out;
}

function serialToIso(serial, date1904) {
  const epoch = date1904 ? Date.UTC(1904, 0, 1) : Date.UTC(1899, 11, 30);
  const iso = new Date(Math.round(serial * 86400) * 1000 + epoch).toISOString();
  return Number.isInteger(serial) ? iso.slice(0, 10) : iso.slice(0, 19);
}

function largestSheetBytes(file) {
  let largest = 0;
  walkZip(file, (entry) => {
    if (/^xl\/worksheets\/[^/]+\.xml$/.test(entry.name)) largest = Math.max(largest, entry.originalSize ?? 0);
    return null;
  });
  return largest;
}

function pickSheet(parts, name) {
  const sheet = name ? parts.sheets.find((entry) => entry.name === name) : parts.sheets.find((entry) => entry.path && /worksheets\//.test(entry.path));
  if (!sheet) throw new Error(name ? `no sheet named "${name}"; sheets: ${parts.sheets.map((entry) => entry.name).join(", ")}` : "the workbook has no worksheet");
  return sheet;
}

const CELL = /<c\b([^>]*?)(?:\/>|>([\s\S]*?)<\/c>)/g;

function parseRow(xml, parts) {
  const open = /<row\b([^>]*)>/.exec(xml);
  if (!open) return null;
  const number = Number(attr(open[1], "r")) || 0;
  const values = [];
  let next = 0;
  CELL.lastIndex = open.index + open[0].length;
  for (let match = CELL.exec(xml); match; match = CELL.exec(xml)) {
    const ref = attr(match[1], "r");
    const col = ref ? refs.parseCell(ref).col - 1 : next;
    next = col + 1;
    const body = match[2];
    if (body === undefined) continue;
    const type = attr(match[1], "t");
    const raw = /<v\b[^>]*>([\s\S]*?)<\/v>/.exec(body);
    let value = null;
    if (type === "inlineStr") value = richText(body);
    else if (!raw || raw[1] === "") continue;
    else if (type === "s") value = parts.strings[Number(raw[1])] ?? "";
    else if (type === "str" || type === "e") value = unescapeXml(raw[1]);
    else if (type === "b") value = raw[1] === "1";
    else {
      const number = Number(raw[1]);
      if (Number.isNaN(number)) value = unescapeXml(raw[1]);
      else value = parts.dateStyles[Number(attr(match[1], "s") ?? -1)] ? serialToIso(number, parts.date1904) : number;
    }
    values[col] = value;
  }
  for (let i = 0; i < values.length; i++) if (values[i] === undefined) values[i] = null;
  return { number, values };
}

// eachRow calls onRow(rowNumber, values) for each row of one sheet, in file
// order, and holds one row in memory at a time. onRow returns false to stop.
function eachRow(file, sheetName, onRow) {
  const parts = readParts(file);
  const sheet = pickSheet(parts, sheetName);
  const decoder = new TextDecoder("utf-8");
  let pending = "";
  let count = 0;
  let stopped = false;
  walkZip(file, (entry) => {
    if (entry.name !== sheet.path) return null;
    return (data, final) => {
      if (stopped) return;
      pending += decoder.decode(data, { stream: !final });
      const rows = pending.split("</row>");
      pending = rows.pop();
      for (const xml of rows) {
        const row = parseRow(xml, parts);
        if (!row) continue;
        count++;
        if (onRow(row.number || count, row.values) === false) {
          stopped = true;
          pending = "";
          return;
        }
      }
    };
  });
  return { sheet: sheet.name, sheets: parts.sheets, date1904: parts.date1904 };
}

module.exports = { eachRow, largestSheetBytes, readParts };
