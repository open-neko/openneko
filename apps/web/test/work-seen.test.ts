import { describe, expect, it } from "vitest";
import { seenMessageId } from "../src/app/(work)/work/work-seen";
import type { MessageRecord, RunRecord, WorkEvent } from "../src/app/(work)/work/work-types";

const run = (status: string): RunRecord => ({
  id: "r1",
  backend: "ax",
  status,
  error: null,
  createdAt: "2026-12-17T10:00:00Z",
  finishedAt: null,
  analysisMinutesSaved: null,
  analysisMinutesBasis: null,
  actorRole: "member",
});
const user: MessageRecord = { id: "q", runId: "r1", role: "user", content: "Hi", createdAt: "2026-12-17T10:00:00Z" };
const placeholder: MessageRecord = { id: "assistant-r1", runId: "r1", role: "assistant", content: "", createdAt: "2026-12-17T10:00:00Z" };
const seen = (status: string, events: WorkEvent[], messages: MessageRecord[] = [user, placeholder]) =>
  seenMessageId({ messages, runs: [run(status)], eventsByRun: { r1: events } });

describe("seenMessageId", () => {
  it("shows nothing before the bot takes the message up", () => {
    expect(seen("running", [])).toBeNull();
    expect(seen("queued", [{ type: "status", message: "Waiting for another question to finish…" }])).toBeNull();
  });
  it("marks the message once the run started", () => {
    expect(seen("running", [{ type: "status", message: "Agent is working…" }])).toBe("q");
  });
  it("drops the mark when the answer arrives or the run ends", () => {
    const working: WorkEvent = { type: "status", message: "Agent is working…" };
    expect(seen("running", [working, { type: "message", role: "assistant", content: "Hello" }])).toBeNull();
    expect(seen("completed", [working])).toBeNull();
    expect(seen("running", [working], [user, { ...placeholder, content: "Hello" }])).toBeNull();
  });
});
