import { createHmac, randomUUID } from "node:crypto";
import { deriveSigningSecret } from "@neko/secret-crypt";
import {
  and,
  db,
  desc,
  eq,
  isNull,
  ne,
  sql,
  work_memory,
  work_memory_event,
  work_message,
  work_run,
} from "@neko/db";
import {
  WORK_MEMORY_KINDS,
  WORK_MEMORY_SCOPES,
  type WorkMemoryContext,
  type WorkMemoryKind,
  type WorkMemoryScope
} from "./memory-types";


type WorkMemory = {
  id: string;
  orgId: string;
  kind: WorkMemoryKind;
  scope: WorkMemoryScope;
  scopeId: string | null;
  text: string;
  pinned: boolean;
  confidence: number;
  metadata: Record<string, unknown>;
  sourceRunId: string | null;
  sourceThreadId: string | null;
  useCount: number;
  lastUsedAt: string | null;
  userId: string | null;
  originId: string | null;
  overridesOriginId: string | null;
  suppressed: boolean;
  promotedFromId: string | null;
  promotedBy: string | null;
  promotedAt: string | null;
  /** SEC6: false = stored integrity hash no longer matches (tampered); dropped from agent context. */
  integrityOk: boolean;
  expiresAt: string | null;
  archivedAt: string | null;
  createdAt: string;
  updatedAt: string;
};

type RememberWorkMemoryInput = WorkMemoryContext & {
  kind: WorkMemoryKind;
  scope?: WorkMemoryScope;
  scopeId?: string | null;
  text: string;
  pinned?: boolean;
  confidence?: number;
  metadata?: Record<string, unknown>;
};

type WorkMemorySearchResult = {
  source: "saved_memory";
  memory: WorkMemory;
  score: number;
};

type WorkArchiveSearchResult = {
  source: "thread_archive" | "run_archive";
  runId: string | null;
  threadId: string;
  role: "user" | "assistant";
  text: string;
  ts: string;
  score: number;
};

type SearchWorkMemoryInput = WorkMemoryContext & {
  query: string;
  limit?: number;
  includeArchives?: boolean;
};

function normalizeNewWorkMemoryScope(
  scope: WorkMemoryScope | undefined,
  ctx: { threadId?: string | null } = {},
): "global" | "thread" {
  if (scope === "thread" && ctx.threadId) return "thread";
  return "global";
}

type WorkMemoryRow = typeof work_memory.$inferSelect;

/** CV2: a member's writes land in their personal layer; everyone else's in the team layer. */
function memoryLayerForActor(actor: {
  userId: string | null;
  role: string | null;
}): string | null {
  return actor.role === "member" && actor.userId ? actor.userId : null;
}

/**
 * The active memory layer: members resolve to their own personal layer,
 * everyone else to the shared team layer (null).
 */
function effectiveMemoryLayer(
  orgId: string,
  actor: { userId: string | null; role: string | null },
): string | null {
  void orgId;
  return memoryLayerForActor(actor);
}

async function resolveRunMemoryLayer(runId: string | null): Promise<string | null> {
  if (!runId) return null;
  const [run] = await db()
    .select({
      orgId: work_run.org_id,
      userId: work_run.actor_user_id,
      role: work_run.actor_role,
    })
    .from(work_run)
    .where(eq(work_run.id, runId))
    .limit(1);
  return run ? effectiveMemoryLayer(run.orgId, run) : null;
}

// Layered visibility (CV2). Team context sees only team rows. A member
// sees their own live personal rows plus team rows whose origin they
// haven't overridden — a personal row pointing overrides_origin_id at a
// team row's origin replaces it (edit) or hides it (suppressed).

function teamMemoryFilter(teamMemory: "*" | ReadonlySet<string> | undefined) {
  if (!teamMemory || teamMemory === "*") return sql`true`;
  const held = `{${[...teamMemory].map((v) => `"${v.replace(/(["\\])/g, "\\$1")}"`).join(",")}}`;
  return sql`(${work_memory.scope} = 'thread'
    or (${work_memory.scope} = 'global' and 'global' = any(${held}::text[]))
    or (${work_memory.scope} = 'database' and ('database:' || coalesce(${work_memory.scope_id}, '')) = any(${held}::text[])))`;
}

function layerVisibilityFilter(userId: string | null | undefined, teamMemory?: "*" | ReadonlySet<string>) {
  const team = teamMemoryFilter(teamMemory);
  if (!userId) return and(isNull(work_memory.user_id), team)!;
  return sql`((${work_memory.user_id} = ${userId} and ${work_memory.suppressed} = false)
    or (${work_memory.user_id} is null and ${team} and not exists (
      select 1 from work_memory p
      where p.org_id = ${work_memory.org_id}
        and p.user_id = ${userId}
        and p.overrides_origin_id = ${work_memory.origin_id}
        and p.archived_at is null
    )))`;
}

/**
 * SEC6: HMAC over the row's identity-bearing fields with a per-org key
 * derived from the deployment secret. A row whose stored hash no longer
 * matches was modified outside this store (DB tampering / memory
 * poisoning) — readers drop it from agent context. Null when the
 * deployment key is unavailable (legacy mode).
 */
function memoryIntegrityHmac(row: {
  orgId: string;
  userId: string | null;
  kind: string;
  scope: string;
  scopeId: string | null;
  text: string;
}): string | null {
  try {
    const key = deriveSigningSecret(`work-memory:${row.orgId}`);
    return createHmac("sha256", key)
      .update(
        [row.userId ?? "", row.kind, row.scope, row.scopeId ?? "", row.text].join(
          "\u0000",
        ),
      )
      .digest("hex");
  } catch {
    return null;
  }
}

/** DATA_LIFECYCLE §4: thread notes are short-lived; durable kinds never expire by default. */
const THREAD_NOTE_TTL_DAYS = 30;

function expiryForKind(kind: WorkMemoryKind, now: Date): Date | null {
  if (kind !== "thread_note") return null;
  return new Date(now.getTime() + THREAD_NOTE_TTL_DAYS * 24 * 60 * 60 * 1000);
}

/** SEC6: keep tampered rows out of anything an agent reads. */
function dropTampered(memories: WorkMemory[]): WorkMemory[] {
  const ok: WorkMemory[] = [];
  for (const memory of memories) {
    if (memory.integrityOk) {
      ok.push(memory);
    } else {
      console.warn(
        `[work-memory] integrity check FAILED for memory ${memory.id} (org ${memory.orgId}) — excluded from agent context`,
      );
    }
  }
  return ok;
}

export async function rememberWorkMemory(input: RememberWorkMemoryInput): Promise<WorkMemory> {
  assertKind(input.kind);
  const scope = normalizeNewWorkMemoryScope(input.scope, {
    threadId: input.threadId ?? null,
  });
  const now = new Date();
  const scopeId = resolveScopeId(scope, input);
  const pinned = input.pinned ?? shouldPinByDefault(input.kind, scope);
  const text = input.text.trim();
  const layerUserId =
    input.userId !== undefined
      ? input.userId
      : await resolveRunMemoryLayer(input.runId ?? null);
  const id = randomUUID();
  const rows = await db()
    .insert(work_memory)
    .values({
      id,
      org_id: input.orgId,
      kind: input.kind,
      scope,
      scope_id: scopeId,
      text,
      pinned,
      confidence: clamp(input.confidence ?? 0.8, 0, 1),
      metadata: input.metadata ?? {},
      source_run_id: input.runId ?? null,
      source_thread_id: input.threadId ?? null,
      user_id: layerUserId,
      origin_id: id,
      integrity_hmac: memoryIntegrityHmac({
        orgId: input.orgId,
        userId: layerUserId,
        kind: input.kind,
        scope,
        scopeId,
        text,
      }),
      expires_at: expiryForKind(input.kind, now),
      // Atomically mark content for the durable embedding dispatcher.
      embedding: null,
      created_at: now,
      updated_at: now,
    })
    .returning();
  const memory = rowToMemory(rows[0]);
  await insertWorkMemoryEvent({
    orgId: input.orgId,
    memoryId: memory.id,
    runId: input.runId ?? null,
    threadId: input.threadId ?? null,
    action: "remember",
    payload: {
      kind: input.kind,
      scope,
      scopeId,
      pinned,
      userId: layerUserId,
      text: input.text.trim(),
    },
  });
  return memory;
}

// Global-only prefetch used by one-shot/headless agents (metric, workflow
// runner). Pulls top-N non-archived global memories ordered by pinned desc,
// updated_at desc. No thread scoping, no semantic match — those agents lean
// on the search tool instead of a wide preload.

export async function searchWorkMemory(
  input: SearchWorkMemoryInput,
): Promise<{ saved: WorkMemorySearchResult[]; archives: WorkArchiveSearchResult[] }> {
  const limit = clamp(Math.floor(input.limit ?? 8), 1, 20);
  const tokens = tokenize(input.query);
  const saved = await searchSavedWorkMemories(input, tokens, limit);
  const archives =
    input.includeArchives === false
      ? []
      : await searchWorkArchiveMessages(input, tokens, limit);

  if (saved.length > 0) {
    await touchWorkMemories(
      input,
      saved.map((result) => result.memory.id),
    );
  }

  return { saved, archives };
}

export async function findConflictingWorkMemories(
  draft: {
    orgId: string;
    text: string;
    kind: WorkMemoryKind;
    scope: WorkMemoryScope;
    scopeId?: string | null;
    userId?: string | null;
  },
  threshold = 0.3,
): Promise<Array<{ memory: WorkMemory; similarity: number }>> {
  assertKind(draft.kind);
  assertScope(draft.scope);
  const scopedById = draft.scope === "thread";
  const rows = await db()
    .select()
    .from(work_memory)
    .where(
      and(
        eq(work_memory.org_id, draft.orgId),
        eq(work_memory.kind, draft.kind),
        eq(work_memory.scope, draft.scope),
        layerVisibilityFilter(draft.userId),
        isNull(work_memory.archived_at),
        ...(scopedById ? [eq(work_memory.scope_id, draft.scopeId ?? "")] : []),
      ),
    );

  const draftTokens = new Set(tokenize(draft.text));
  if (draftTokens.size === 0) return [];

  return rows
    .map((row) => {
      const memory = rowToMemory(row);
      const memoryTokens = new Set(tokenize(memory.text));
      return { memory, similarity: jaccard(draftTokens, memoryTokens) };
    })
    .filter((result) => result.similarity >= threshold)
    .sort((a, b) => b.similarity - a.similarity);
}

async function searchSavedWorkMemories(
  input: SearchWorkMemoryInput,
  tokens: string[],
  limit: number,
): Promise<WorkMemorySearchResult[]> {
  const rows = await db()
    .select()
    .from(work_memory)
    .where(
      and(
        eq(work_memory.org_id, input.orgId),
        layerVisibilityFilter(input.userId),
        isNull(work_memory.archived_at),
      ),
    )
    .orderBy(desc(work_memory.pinned), desc(work_memory.updated_at))
    .limit(1000);
  const query = input.query.trim();
  return dropTampered(rows.map(rowToMemory))
    .map((memory) => ({ source: "saved_memory" as const, memory, score: scoreMemory(memory, query, tokens, input) }))
    .filter((result) => result.score > 0 || tokens.length === 0)
    .sort((a, b) => b.score - a.score || b.memory.updatedAt.localeCompare(a.memory.updatedAt))
    .slice(0, limit);
}

async function searchWorkArchiveMessages(
  input: SearchWorkMemoryInput,
  tokens: string[],
  limit: number,
): Promise<WorkArchiveSearchResult[]> {
  if (tokens.length === 0) return [];
  const rows = await db()
    .select({
      runId: work_message.run_id,
      threadId: work_message.thread_id,
      role: work_message.role,
      content: work_message.content,
      createdAt: work_message.created_at,
    })
    .from(work_message)
    .where(
      input.runId
        ? and(eq(work_message.org_id, input.orgId), ne(work_message.run_id, input.runId))
        : eq(work_message.org_id, input.orgId),
    )
    .orderBy(desc(work_message.created_at))
    .limit(500);

  return rows
    .map((row) => {
      const text = row.content.trim();
      if (!text) return null;
      const score = scoreArchive(text, row, input.query, tokens, input);
      if (score <= 0) return null;
      return {
        source: row.runId ? "run_archive" : "thread_archive",
        runId: row.runId,
        threadId: row.threadId,
        role: row.role as "user" | "assistant",
        text: truncate(text, 1200),
        ts: row.createdAt.toISOString(),
        score,
      } satisfies WorkArchiveSearchResult;
    })
    .filter((result): result is WorkArchiveSearchResult => result !== null)
    .sort((a, b) => b.score - a.score || b.ts.localeCompare(a.ts))
    .slice(0, limit);
}

async function touchWorkMemories(ctx: WorkMemoryContext, ids: string[]): Promise<void> {
  const unique = Array.from(new Set(ids));
  if (unique.length === 0) return;
  const now = new Date();
  for (const id of unique) {
    await db()
      .update(work_memory)
      .set({
        use_count: sql`${work_memory.use_count} + 1`,
        last_used_at: now,
      })
      .where(and(eq(work_memory.org_id, ctx.orgId), eq(work_memory.id, id)));
    await insertWorkMemoryEvent({
      orgId: ctx.orgId,
      memoryId: id,
      runId: ctx.runId ?? null,
      threadId: ctx.threadId ?? null,
      action: "search_hit",
      payload: {},
    });
  }
}

async function insertWorkMemoryEvent(input: {
  orgId: string;
  memoryId: string | null;
  runId: string | null;
  threadId: string | null;
  action: string;
  payload: Record<string, unknown>;
}): Promise<void> {
  await db().insert(work_memory_event).values({
    org_id: input.orgId,
    memory_id: input.memoryId,
    run_id: input.runId,
    thread_id: input.threadId,
    action: input.action,
    payload: input.payload,
  });
}

function rowToMemory(row: WorkMemoryRow): WorkMemory {
  // SEC6: verify on read. Pre-SEC6 rows (null hash) and key-less
  // deployments stay trusted; only an actual mismatch flags.
  const expected = row.integrity_hmac
    ? memoryIntegrityHmac({
        orgId: row.org_id,
        userId: row.user_id,
        kind: row.kind,
        scope: row.scope,
        scopeId: row.scope_id,
        text: row.text,
      })
    : null;
  const integrityOk = !row.integrity_hmac || !expected || expected === row.integrity_hmac;
  return {
    integrityOk,
    expiresAt: row.expires_at ? row.expires_at.toISOString() : null,
    id: row.id,
    orgId: row.org_id,
    kind: row.kind as WorkMemoryKind,
    scope: row.scope as WorkMemoryScope,
    scopeId: row.scope_id,
    text: row.text,
    pinned: row.pinned,
    confidence: row.confidence,
    metadata: asRecord(row.metadata),
    sourceRunId: row.source_run_id,
    sourceThreadId: row.source_thread_id,
    useCount: row.use_count,
    lastUsedAt: row.last_used_at ? row.last_used_at.toISOString() : null,
    userId: row.user_id,
    originId: row.origin_id,
    overridesOriginId: row.overrides_origin_id,
    suppressed: row.suppressed,
    promotedFromId: row.promoted_from_id,
    promotedBy: row.promoted_by,
    promotedAt: row.promoted_at ? row.promoted_at.toISOString() : null,
    archivedAt: row.archived_at ? row.archived_at.toISOString() : null,
    createdAt: row.created_at.toISOString(),
    updatedAt: row.updated_at.toISOString(),
  };
}

function scoreMemory(
  memory: WorkMemory,
  query: string,
  tokens: string[],
  ctx: WorkMemoryContext,
): number {
  let score = scoreText(memory.text, query, tokens);
  score += scoreText(`${memory.kind} ${memory.scope} ${memory.scopeId ?? ""}`, query, tokens) * 0.4;
  if (memory.pinned) score += 3;
  if (memory.scope === "global") score += 1;
  if (memory.scope === "thread" && memory.scopeId === ctx.threadId) score += 3;
  return score;
}

function scoreArchive(
  text: string,
  row: { threadId: string; role: string },
  query: string,
  tokens: string[],
  ctx: WorkMemoryContext,
): number {
  let score = scoreText(text, query, tokens);
  if (row.threadId === ctx.threadId) score += 2;
  if (row.role === "user") score += 1;
  return score;
}

function scoreText(text: string, query: string, tokens: string[]): number {
  const lower = text.toLowerCase();
  const phrase = query.trim().toLowerCase();
  let score = phrase && lower.includes(phrase) ? 8 : 0;
  for (const token of tokens) {
    if (lower.includes(token)) score += 2;
  }
  return score;
}

function resolveScopeId(scope: "global" | "thread", input: WorkMemoryContext & { scopeId?: string | null }): string | null {
  if (scope === "global") return null;
  if (input.scopeId) return input.scopeId;
  if (scope === "thread") return input.threadId ?? null;
  return null;
}

function shouldPinByDefault(kind: WorkMemoryKind, scope: WorkMemoryScope): boolean {
  if (scope === "thread") return false;
  return kind === "preference" || kind === "business_rule" || kind === "metric_definition";
}

function tokenize(query: string): string[] {
  const seen = new Set<string>();
  const raw = query.toLowerCase().match(/[a-z0-9][a-z0-9_-]+/g) ?? [];
  for (const token of raw) {
    if (token.length >= 2) seen.add(token);
    if (seen.size >= 12) break;
  }
  return Array.from(seen);
}

function jaccard(a: Set<string>, b: Set<string>): number {
  if (a.size === 0 && b.size === 0) return 0;
  let intersection = 0;
  for (const token of a) if (b.has(token)) intersection += 1;
  const union = a.size + b.size - intersection;
  return union === 0 ? 0 : intersection / union;
}

function truncate(text: string, max: number): string {
  return text.length <= max ? text : `${text.slice(0, max - 3)}...`;
}

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function assertKind(kind: string): asserts kind is WorkMemoryKind {
  if (!WORK_MEMORY_KINDS.includes(kind as WorkMemoryKind)) {
    throw new Error(`Invalid work memory kind: ${kind}`);
  }
}

function assertScope(scope: string): asserts scope is WorkMemoryScope {
  if (!WORK_MEMORY_SCOPES.includes(scope as WorkMemoryScope)) {
    throw new Error(`Invalid work memory scope: ${scope}`);
  }
}

function clamp(n: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, n));
}
