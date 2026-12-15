import { createServer, type Server } from "node:net";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { afterEach, expect, it, vi } from "vitest";
import { embedText, embeddingModel } from "../src/embedding";

let server: Server | undefined;
let dir: string | undefined;

async function fakeServe(reply: (frame: Record<string, unknown>) => unknown[]): Promise<Array<Record<string, unknown>>> {
  dir = await mkdtemp(join(tmpdir(), "embed-"));
  const socket = join(dir, "serve.sock");
  const seen: Array<Record<string, unknown>> = [];
  server = createServer((conn) => {
    createInterface({ input: conn }).once("line", (line) => {
      const frame = JSON.parse(line) as Record<string, unknown>;
      seen.push(frame);
      for (const out of reply(frame)) conn.write(`${JSON.stringify(out)}\n`);
      conn.end();
    });
  });
  await new Promise<void>((done) => server!.listen(socket, done));
  vi.stubEnv("OPENNEKO_SERVE_SOCKET", socket);
  return seen;
}

function on(key = "secret", dimensions = "256") {
  vi.stubEnv("NEKO_EMBEDDING_URL", "http://embedder:5003/v1/");
  vi.stubEnv("NEKO_EMBEDDING_MODEL", "google/embeddinggemma-2");
  vi.stubEnv("NEKO_EMBEDDING_API_KEY", key);
  vi.stubEnv("NEKO_EMBEDDING_DIMENSIONS", dimensions);
}

it("sends one embed frame to serve with the key in its own field", async () => {
  on();
  const vector = Array.from({ length: 256 }, (_, i) => (i === 0 ? 1 : 0));
  const seen = await fakeServe(() => [{ type: "result", result: { vectors: [vector], model: "google/embeddinggemma-2" } }, { type: "exit", code: 0 }]);
  expect(embeddingModel()).toBe("google/embeddinggemma-2@256");
  expect(await embedText(" hello ")).toEqual(vector);
  expect(seen).toEqual([{
    type: "embed",
    model_key: "secret",
    embed: { url: "http://embedder:5003/v1", model: "google/embeddinggemma-2", dimensions: 256, input: ["hello"] },
  }]);
});

it("sends no key or dimensions when none are set", async () => {
  on("", "");
  const seen = await fakeServe(() => [{ type: "result", result: { vectors: [[0.5, 0.5]], model: "m" } }, { type: "exit", code: 0 }]);
  expect(await embedText("hello")).toEqual([0.5, 0.5]);
  expect(seen[0]).toEqual({ type: "embed", embed: { url: "http://embedder:5003/v1", model: "google/embeddinggemma-2", input: ["hello"] } });
  expect(embeddingModel()).toBe("google/embeddinggemma-2");
});
