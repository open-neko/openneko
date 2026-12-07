export type WriteState =
  | { kind: "idle" }
  | { kind: "saving" }
  | { kind: "loaded"; message: string }
  | { kind: "failed"; message: string; restored: boolean };

type WriteReply = { ok?: boolean; error?: string; restored?: boolean; version?: string; result?: { version?: string; changed?: boolean }; changed?: boolean };

// A config write answers only when GraphJin serves the new configuration,
// or when OpenNeko has put the old one back.
export async function writeConfig(path: string, body: unknown, onState: (state: WriteState) => void): Promise<boolean> {
  onState({ kind: "saving" });
  try {
    const res = await fetch(path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    const reply = (await res.json().catch(() => null)) as WriteReply | null;
    if (!res.ok) {
      onState({ kind: "failed", message: reply?.error ?? `HTTP ${res.status}`, restored: reply?.restored === true });
      return false;
    }
    const version = reply?.result?.version ?? reply?.version;
    const changed = reply?.result?.changed ?? reply?.changed;
    onState({
      kind: "loaded",
      message: changed === false ? "Nothing changed." : `Saved. GraphJin serves version ${version ?? "new"}.`,
    });
    return true;
  } catch (e) {
    onState({
      kind: "failed",
      message: `${e instanceof Error ? e.message : String(e)}. The change can still be in progress; look at the history.`,
      restored: false,
    });
    return false;
  }
}
