import type { VoiceEvent } from "./transcript";

type Engine = {
  memory: WebAssembly.Memory;
  tinyasr_alloc(n: number): number;
  tinyasr_dealloc(p: number, n: number): void;
  tinyasr_clock(): number;
  tinyasr_load(asr: number, asrLen: number, vad: number, vadLen: number, err: number, errLen: number): number;
  tinyasr_session_new(models: number, lang: number, clock: number, beam: number, lowCpu: number, err: number, errLen: number): number;
  tinyasr_session_push(session: number, pcm: number, n: number): number;
  tinyasr_session_finish(session: number): number;
  tinyasr_session_free(session: number): void;
};

export type EngineRequest =
  | { type: "load"; engines: ArrayBuffer[]; vad: ArrayBuffer; model: ArrayBuffer }
  | { type: "start"; id: number; language: string }
  | { type: "audio"; id: number; pcm: Float32Array }
  | { type: "stop"; id: number };

export type EngineReply =
  | { type: "loaded" }
  | { type: "events"; id: number; events: VoiceEvent[] }
  | { type: "stopped"; id: number }
  | { type: "error"; message: string; badPack: boolean };

const GREEDY = 1;
const ERROR_BYTES = 512;
const scope = self as unknown as { onmessage: ((event: MessageEvent<EngineRequest>) => void) | null; postMessage(reply: EngineReply): void };

let engine: Engine;
let models = 0;
let session = 0;
let sessionId = 0;

function readText(p: number): string {
  const bytes = new Uint8Array(engine.memory.buffer);
  return new TextDecoder().decode(bytes.slice(p, bytes.indexOf(0, p)));
}

function withBytes<T>(bytes: Uint8Array, run: (p: number) => T): T {
  const p = engine.tinyasr_alloc(bytes.length);
  new Uint8Array(engine.memory.buffer).set(bytes, p);
  try {
    return run(p);
  } finally {
    engine.tinyasr_dealloc(p, bytes.length);
  }
}

function orThrow(run: (err: number) => number): number {
  return withBytes(new Uint8Array(ERROR_BYTES), (err) => {
    const p = run(err);
    if (!p) throw new Error(readText(err) || "the voice engine did not start");
    return p;
  });
}

function send(p: number) {
  if (p) scope.postMessage({ type: "events", id: sessionId, events: JSON.parse(readText(p)) as VoiceEvent[] });
}

function endSession() {
  if (session) engine.tinyasr_session_free(session);
  session = 0;
}

scope.onmessage = ({ data }) => {
  let readingPack = false;
  try {
    if (data.type === "load") {
      const binary = data.engines.find((bytes) => WebAssembly.validate(bytes));
      if (!binary) throw new Error("this browser cannot run the voice engine");
      const instance = new WebAssembly.Instance(new WebAssembly.Module(binary), {
        env: { now: () => performance.now() / 1000 },
      });
      engine = instance.exports as unknown as Engine;
      const { model, vad } = data;
      readingPack = true;
      models = withBytes(new Uint8Array(model), (m) =>
        withBytes(new Uint8Array(vad), (v) =>
          orThrow((err) => engine.tinyasr_load(m, model.byteLength, v, vad.byteLength, err, ERROR_BYTES)),
        ),
      );
      scope.postMessage({ type: "loaded" });
    } else if (data.type === "start") {
      endSession();
      sessionId = data.id;
      session = withBytes(new TextEncoder().encode(`${data.language}\0`), (lang) =>
        orThrow((err) => engine.tinyasr_session_new(models, lang, engine.tinyasr_clock(), GREEDY, 0, err, ERROR_BYTES)),
      );
    } else if (data.id === sessionId && session) {
      if (data.type === "audio") {
        const { pcm } = data;
        withBytes(new Uint8Array(pcm.buffer, pcm.byteOffset, pcm.byteLength), (p) =>
          send(engine.tinyasr_session_push(session, p, pcm.length)),
        );
      } else {
        send(engine.tinyasr_session_finish(session));
        endSession();
        scope.postMessage({ type: "stopped", id: data.id });
      }
    }
  } catch (error) {
    scope.postMessage({ type: "error", message: error instanceof Error ? error.message : String(error), badPack: readingPack });
  }
};
