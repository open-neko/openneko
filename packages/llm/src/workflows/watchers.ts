import { and, db, eq, watcher } from "@neko/db";
/**
 * OL4 — watchers, polling v1. A watcher runs a DeepORG query on its
 * cadence, pulls one value out of the result, evaluates the condition,
 * and fires its linked workflow (WORKFLOW_RUN_FIRE) when it holds.
 * Debounce stops a persistent condition from re-firing every sweep;
 * `changed` watches the value itself rather than a threshold.
 */

const WATCHER_OPS = ["gt", "gte", "lt", "lte", "eq", "ne", "changed"] as const;
export type WatcherOp = (typeof WATCHER_OPS)[number];

export type WatcherRecord = {
  id: string;
  orgId: string;
  workflowId: string;
  name: string;
  description: string;
  enabled: boolean;
  query: string;
  valuePath: string;
  op: WatcherOp;
  threshold: unknown;
  cadenceSeconds: number;
  debounceSeconds: number;
  cooldownSeconds: number;
  dedupeKey: string | null;
  activation: string | null;
  variables: Record<string, unknown>;
  severity: string;
  lastCheckedAt: Date | null;
  lastFiredAt: Date | null;
  lastValue: unknown;
  lastError: string | null;
  createdAt: Date;
  updatedAt: Date;
};

type UpsertWatcherInput = {
  orgId: string;
  workflowId: string;
  name: string;
  description?: string;
  enabled?: boolean;
  query: string;
  valuePath: string;
  op: WatcherOp;
  threshold?: unknown;
  cadenceSeconds?: number;
  debounceSeconds?: number;
  severity?: "low" | "medium" | "high" | "critical";
};

function toRecord(row: typeof watcher.$inferSelect): WatcherRecord {
  return {
    id: row.id,
    orgId: row.org_id,
    workflowId: row.workflow_id,
    name: row.name,
    description: row.description,
    enabled: row.enabled,
    query: row.query,
    valuePath: row.value_path,
    op: row.op as WatcherOp,
    threshold: row.threshold,
    cadenceSeconds: row.cadence_seconds,
    debounceSeconds: row.debounce_seconds,
    cooldownSeconds: row.cooldown_seconds,
    dedupeKey: row.dedupe_key,
    activation: row.activation,
    variables: row.variables_json,
    severity: row.severity,
    lastCheckedAt: row.last_checked_at,
    lastFiredAt: row.last_fired_at,
    lastValue: row.last_value,
    lastError: row.last_error,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

export async function upsertWatcher(
  input: UpsertWatcherInput,
): Promise<WatcherRecord> {
  if (!(WATCHER_OPS as readonly string[]).includes(input.op)) {
    throw new Error(`Invalid watcher op: ${input.op}`);
  }
  const now = new Date();
  const values = {
    workflow_id: input.workflowId,
    description: input.description ?? "",
    enabled: input.enabled ?? true,
    query: input.query,
    value_path: input.valuePath,
    op: input.op,
    threshold: input.threshold ?? null,
    cadence_seconds: Math.max(60, input.cadenceSeconds ?? 300),
    debounce_seconds: Math.max(0, input.debounceSeconds ?? 3600),
    severity: input.severity ?? "medium",
    updated_at: now,
  };
  const [existing] = await db()
    .select({ id: watcher.id })
    .from(watcher)
    .where(and(eq(watcher.org_id, input.orgId), eq(watcher.name, input.name)))
    .limit(1);
  const [row] = existing
    ? await db()
        .update(watcher)
        .set(values)
        .where(eq(watcher.id, existing.id))
        .returning()
    : await db()
        .insert(watcher)
        .values({ org_id: input.orgId, name: input.name, ...values })
        .returning();
  return toRecord(row);
}

export async function listWatchers(orgId: string): Promise<WatcherRecord[]> {
  const rows = await db()
    .select()
    .from(watcher)
    .where(eq(watcher.org_id, orgId))
    .orderBy(watcher.name);
  return rows.map(toRecord);
}
