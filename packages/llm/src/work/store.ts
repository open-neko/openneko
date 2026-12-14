import {
  and,
  db,
  eq,
  work_message,
  work_run,
  work_run_event,
  work_thread
} from "@neko/db";
import type { AgentEvent } from "../agent-backend";
// Deterministic thread id per channel conversation, so repeated inbound messages
// reuse one work_thread (and its history) instead of spawning a new one each turn.
// Truncates the thread at and after the given run: deletes that run plus
// every later run in the thread (events cascade via FK), wipes the user
// + assistant messages tied to those runs, and clears the thread's
// backendState so a resumed run cannot re-inject the dropped turns
// from its persisted SDK session. Returns the run's `created_at` so the
// caller can verify it pointed at a real row.

export async function getWorkThread(orgId: string, threadId: string) {
  const rows = await db()
    .select()
    .from(work_thread)
    .where(
      and(
        eq(work_thread.org_id, orgId),
        eq(work_thread.id, threadId),
      ),
    )
    .limit(1);
  return rows[0] ?? null;
}

export async function setWorkThreadBackendState(
  threadId: string,
  backendState: Record<string, unknown>,
) {
  await db()
    .update(work_thread)
    .set({
      backend_state: backendState,
      updated_at: new Date(),
    })
    .where(eq(work_thread.id, threadId));
}

async function touchWorkThread(
  threadId: string,
  opts: { title?: string } = {},
) {
  const patch: Record<string, unknown> = {
    updated_at: new Date(),
    last_message_at: new Date(),
  };
  if (opts.title !== undefined) patch.title = opts.title;
  await db().update(work_thread).set(patch).where(eq(work_thread.id, threadId));
}

// Persist a run's agent-estimated analysis value (server-clamped minutes +
// the one-line basis). Separate from finishWorkRun because the estimate is
// parsed from the run's value fence after the run is marked finished.

export async function createWorkMessage(args: {
  orgId: string;
  threadId: string;
  runId: string | null;
  role: "user" | "assistant";
  content: string;
}) {
  const rows = await db()
    .insert(work_message)
    .values({
      org_id: args.orgId,
      thread_id: args.threadId,
      run_id: args.runId,
      role: args.role,
      content: args.content,
    })
    .returning();
  await touchWorkThread(args.threadId);
  return rows[0];
}

/**
 * Append an event to a run's event stream. Returns the Postgres-
 * assigned `id` (bigserial, globally monotonic). Callers don't manage
 * any seq — ordering is naturally preserved by insertion order, and
 * the SSE cursor is just "id > $lastId".
 */
export async function appendWorkRunEvent(args: {
  orgId: string;
  threadId: string;
  runId: string;
  event: AgentEvent;
}): Promise<number> {
  const [row] = await db()
    .insert(work_run_event)
    .values({
      org_id: args.orgId,
      thread_id: args.threadId,
      run_id: args.runId,
      kind: args.event.type,
      payload: args.event,
    })
    .returning({ id: work_run_event.id });
  const eventId = row?.id ?? 0;
  if (args.event.type === "tool_start" && eventId > 0) {
    const { recordSkillUsageFromEvent } = await import("./skill-usage");
    await recordSkillUsageFromEvent({
      orgId: args.orgId,
      threadId: args.threadId,
      runId: args.runId,
      event: args.event,
      triggeringEventId: eventId,
    });
  }
  return eventId;
}

export async function getWorkRun(orgId: string, runId: string) {
  const rows = await db()
    .select()
    .from(work_run)
    .where(and(eq(work_run.org_id, orgId), eq(work_run.id, runId)))
    .limit(1);
  return rows[0] ?? null;
}
