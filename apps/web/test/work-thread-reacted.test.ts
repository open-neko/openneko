import { describe, expect, it } from "vitest";
import { withAssistantTimelinePlaceholders } from "../src/app/(work)/work/work-thread";
import type { RunRecord, ThreadBundle, WorkEvent } from "../src/app/(work)/work/work-types";

const run = (status: string): RunRecord => ({
  id: "run-1",
  backend: "ax",
  status,
  error: null,
  createdAt: "2026-12-17T10:00:01.000Z",
  finishedAt: null,
  analysisMinutesSaved: null,
  analysisMinutesBasis: null,
  actorRole: "member",
});

const bundle = (status: string, events: WorkEvent[]): ThreadBundle => ({
  thread: { id: "t", title: "", createdAt: "", updatedAt: "", lastMessageAt: "" },
  runs: [run(status)],
  messages: [{ id: "q", runId: "run-1", role: "user", content: "Thanks!", createdAt: "2026-12-17T10:00:01.000Z" }],
  eventsByRun: { "run-1": events },
});

const assistant = (b: ThreadBundle) => b.messages.filter((m) => m.role === "assistant");

describe("a bot that reacts in place of a reply", () => {
  it("leaves no bot bubble for a finished run with no words and no cards", () => {
    const events: WorkEvent[] = [
      { type: "status", message: "Agent is working…" },
      { type: "message", role: "assistant", content: "👍" },
      { type: "answer_reset" },
      { type: "done", result: { status: "completed" } },
    ];
    expect(assistant(withAssistantTimelinePlaceholders(bundle("completed", events)))).toEqual([]);
  });

  it("keeps the bubble of a running run and of a finished run with words", () => {
    const status: WorkEvent[] = [{ type: "status", message: "Agent is working…" }];
    expect(assistant(withAssistantTimelinePlaceholders(bundle("running", status)))).toHaveLength(1);
    const words: WorkEvent[] = [...status, { type: "message", role: "assistant", content: "Done." }];
    expect(assistant(withAssistantTimelinePlaceholders(bundle("completed", words)))[0]?.content).toBe("Done.");
  });
});
