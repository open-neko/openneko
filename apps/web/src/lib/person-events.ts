// One stream of server-sent events tells this client that a chat, a run, a
// reaction, a bot, the computer of the person, a workflow run, an approval or the
// business profile changed. A listener reads the change
// through the API. "resync" means: read everything again.

export type PersonEvent = {
  type: "resync" | "run" | "message" | "reactions" | "bots" | "computer" | "workflow_runs" | "approvals" | "profile";
  threadId?: string;
  runId?: string;
  status?: string;
};

type Listener = (event: PersonEvent) => void;

const RECONNECT_MS = 5_000;
const SHARED = "openneko-person-events";
const listeners = new Set<Listener>();
let source: EventSource | null = null;
let retry: number | null = null;
let channel: BroadcastChannel | null = null;
let release: (() => void) | null = null;

function emit(event: PersonEvent) {
  for (const listener of [...listeners]) listener(event);
}

function connect() {
  if (source || typeof EventSource === "undefined") return;
  const es = new EventSource("/api/v1/my/events");
  source = es;
  es.onmessage = (message) => {
    try {
      const read = JSON.parse(message.data) as PersonEvent | { type: "hello" };
      const event: PersonEvent = read.type === "hello" ? { type: "resync" } : read;
      channel?.postMessage(event);
      emit(event);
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

// A browser gives one site only a few connections. The tabs of one browser
// share one stream: the tab that holds the lock reads it and tells the rest.
function start() {
  if (typeof BroadcastChannel === "undefined" || !navigator.locks) {
    connect();
    return;
  }
  if (channel) return;
  const own = new BroadcastChannel(SHARED);
  channel = own;
  own.onmessage = (message) => emit(message.data as PersonEvent);
  void navigator.locks.request(SHARED, () => {
    if (channel !== own) return;
    connect();
    return new Promise<void>((resolve) => {
      release = resolve;
    });
  });
}

function stop() {
  source?.close();
  source = null;
  channel?.close();
  channel = null;
  release?.();
  release = null;
  if (retry !== null) {
    window.clearTimeout(retry);
    retry = null;
  }
}

export function onPersonEvent(listener: Listener): () => void {
  listeners.add(listener);
  start();
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) stop();
  };
}

/** Calls refresh for each event of the given types, and after a reconnect. */
export function onChange(types: PersonEvent["type"][], refresh: () => void): () => void {
  return onPersonEvent((event) => {
    if (event.type === "resync" || types.includes(event.type)) refresh();
  });
}
