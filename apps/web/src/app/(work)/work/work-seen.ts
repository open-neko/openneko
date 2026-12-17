import { isRunInFlight, streamedAnswerText } from "./work-thread";
import type { ThreadBundle } from "./work-types";

const WAITING = "Waiting for another question to finish…";

/** The newest message of the person once the bot took it up, until the answer starts. */
export function seenMessageId(bundle: Pick<ThreadBundle, "messages" | "runs" | "eventsByRun">): string | null {
  const index = bundle.messages.findLastIndex((message) => message.role === "user");
  const message = bundle.messages[index];
  if (!message?.runId) return null;
  if (bundle.messages.slice(index + 1).some((later) => later.role === "assistant" && later.content.trim())) return null;
  const run = bundle.runs.find((candidate) => candidate.id === message.runId);
  if (!run || !isRunInFlight(run)) return null;
  const events = bundle.eventsByRun[run.id] ?? [];
  const started = events.some((event) => !(event.type === "status" && event.message === WAITING));
  return started && streamedAnswerText(events) === "" ? message.id : null;
}
