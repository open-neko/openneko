// Downloads the pinned voice engine into public/voice/<revision>, checked by sha256.
import { createHash } from "node:crypto";
import { mkdirSync, readFileSync, readdirSync, renameSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const { source, revision, files } = JSON.parse(readFileSync(path.join(web, "src/lib/voice/files.json"), "utf8")).engine;
const root = path.join(web, "public/voice");
const dir = path.join(root, revision);
const digest = (data) => createHash("sha256").update(data).digest("hex");

mkdirSync(dir, { recursive: true });
for (const entry of readdirSync(root)) {
  if (entry !== revision) rmSync(path.join(root, entry), { recursive: true });
}
for (const entry of readdirSync(dir)) {
  if (!(entry in files)) rmSync(path.join(dir, entry));
}

function present(file, sha256) {
  try {
    return digest(readFileSync(file)) === sha256;
  } catch {
    return false;
  }
}

async function download(url, sha256) {
  let failure;
  for (let attempt = 0; attempt < 4; attempt++) {
    if (attempt) await new Promise((resolve) => setTimeout(resolve, 1000 * 2 ** attempt));
    try {
      const response = await fetch(url);
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      const data = Buffer.from(await response.arrayBuffer());
      if (digest(data) !== sha256) throw new Error("the checksum does not match");
      return data;
    } catch (error) {
      failure = error;
    }
  }
  throw new Error(`could not download ${url}: ${failure.message}`);
}

await Promise.all(
  Object.entries(files).map(async ([name, { from, sha256 }]) => {
    const target = path.join(dir, name);
    if (present(target, sha256)) return;
    const data = await download(`${source}/${revision}/${from}`, sha256);
    writeFileSync(`${target}.${process.pid}`, data);
    renameSync(`${target}.${process.pid}`, target);
    console.log(`voice: ${name}`);
  }),
);
