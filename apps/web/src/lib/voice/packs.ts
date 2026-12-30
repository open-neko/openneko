import files from "./files.json";
import { VOICE_LANGUAGE_NAMES, type VoiceLanguage } from "./language";

const { engine, models } = files;
const CACHE_PREFIX = "openneko-voice-";
const CACHE = `${CACHE_PREFIX}${engine.revision}-${models.revision}`;
const ENGINES = ["tinyasr-relaxed.wasm", "tinyasr.wasm"].map((name) => `/voice/${engine.revision}/${name}`);

const modelUrl = (name: keyof typeof models.files) =>
  `${models.source}/${models.revision}/${models.files[name].from}`;
const urlsFor = (language: VoiceLanguage) => [...ENGINES, modelUrl("vad"), modelUrl(language)];

export type VoicePack = { engines: ArrayBuffer[]; vad: ArrayBuffer; model: ArrayBuffer };

export async function hasPack(language: VoiceLanguage): Promise<boolean> {
  const cache = await caches.open(CACHE);
  const found = await Promise.all(urlsFor(language).map((url) => cache.match(url)));
  return found.every(Boolean);
}

async function download(url: string, onBytes: (count: number) => void): Promise<ArrayBuffer> {
  const res = await fetch(url, { cache: "no-store", credentials: "omit" });
  if (!res.ok || !res.body || res.headers.get("content-type")?.includes("text/html")) {
    throw new Error(`${url}: HTTP ${res.status}`);
  }
  const counted = res.body.pipeThrough(
    new TransformStream<Uint8Array, Uint8Array>({
      transform(chunk, controller) {
        onBytes(chunk.byteLength);
        controller.enqueue(chunk);
      },
    }),
  );
  return new Response(counted).arrayBuffer();
}

async function sha256(data: ArrayBuffer): Promise<string> {
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", data));
  return Array.from(digest, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

/** Keeps the pack of one language in this browser and drops the others. */
export async function installPack(language: VoiceLanguage, onProgress: (share: number) => void): Promise<void> {
  const cache = await caches.open(CACHE);
  const wanted: { url: string; bytes: number; sha256: string | null }[] = [
    ...ENGINES.map((url) => ({ url, bytes: 0, sha256: null })),
    ...(["vad", language] as const).map((name) => ({ ...models.files[name], url: modelUrl(name) })),
  ];
  const stored = await Promise.all(wanted.map(({ url }) => cache.match(url)));
  const missing = wanted.filter((_, index) => !stored[index]);
  const total = missing.reduce((sum, { bytes }) => sum + bytes, 0);
  let received = 0;
  await Promise.all(
    missing.map(async (file) => {
      const data = await download(file.url, (count) => {
        if (!file.bytes) return;
        received += count;
        onProgress(Math.min(1, received / total));
      });
      if (file.sha256 && (await sha256(data)) !== file.sha256) throw new Error(`${file.url}: the checksum does not match`);
      await cache.put(file.url, new Response(data));
    }),
  );
  await Promise.all(
    (Object.keys(VOICE_LANGUAGE_NAMES) as VoiceLanguage[])
      .filter((other) => other !== language)
      .map((other) => cache.delete(modelUrl(other))),
  );
  for (const key of await caches.keys()) {
    if (key.startsWith(CACHE_PREFIX) && key !== CACHE) await caches.delete(key);
  }
}

export async function removePacks(): Promise<void> {
  await caches.delete(CACHE);
}

async function read(cache: Cache, url: string): Promise<ArrayBuffer> {
  const res = await cache.match(url);
  if (!res?.body) throw new Error(`${url} is not on this device`);
  const data = await res.arrayBuffer();
  const [a, b] = new Uint8Array(data, 0, 2);
  if (a !== 0x1f || b !== 0x8b) return data;
  return new Response(new Blob([data]).stream().pipeThrough(new DecompressionStream("gzip"))).arrayBuffer();
}

export async function readPack(language: VoiceLanguage): Promise<VoicePack> {
  const cache = await caches.open(CACHE);
  const [vad, model, ...engines] = await Promise.all([modelUrl("vad"), modelUrl(language), ...ENGINES].map((url) => read(cache, url)));
  return { engines, vad, model };
}
