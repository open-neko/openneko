// One stream of server-sent events tells this client that a chat, a run, a
// bot or the computer of the person changed. A listener reads the change
// through the API. "resync" means: read everything again.

export type PersonEvent = {
  type: "resync" | "run" | "message" | "bots" | "computer";
  threadId?: string;
  runId?: string;
  status?: string;
};

type Listener = (event: PersonEvent) => void;

const RECONNECT_MS = 5_000;
const listeners = new Set<Listener>();
let source: EventSource | null = null;
let retry: number | null = null;

function emit(event: PersonEvent) {
  for (const listener of [...listeners]) listener(event);
}

function connect() {
  if (source || typeof EventSource === "undefined") return;
  const es = new EventSource("/api/v1/my/events");
  source = es;
  es.onmessage = (message) => {
    try {
      const event = JSON.parse(message.data) as PersonEvent | { type: "hello" };
      emit(event.type === "hello" ? { type: "resync" } : event);
    } catch {
      // A line that is not JSON carries no change.
    }
  };
  es.onerror = () => {
    // The browser connects again by itself unless the server refused.
    if (es.readyState !== EventSource.CLOSED) return;
    source = null;
    if (listeners.size > 0 && retry === null) {
      retry = window.setTimeout(() => {
        retry = null;
        if (listeners.size > 0) connect();
      }, RECONNECT_MS);
    }
  };
}

export function onPersonEvent(listener: Listener): () => void {
  listeners.add(listener);
  connect();
  return () => {
    listeners.delete(listener);
    if (listeners.size > 0) return;
    source?.close();
    source = null;
    if (retry !== null) {
      window.clearTimeout(retry);
      retry = null;
    }
  };
}
