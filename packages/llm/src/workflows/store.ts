import {
  and,
  db,
  desc,
  eq,
  workflow_definition,
  workflow_output,
  workflow_run,
} from "@neko/db";
import {
  compileWorkflowApiBatchContract,
  type WorkflowApiBatchDefinition,
} from "./api-contract";

type WorkflowStep = {
  id: string;
  description: string;
  /** Present on a deterministic step that runs before the agent turn. */
  script?: WorkflowScript;
};

type WorkflowScript = {
  /** Skill that bundles the script; its directory is SKILL_DIR. */
  skill: string;
  /** Program and arguments, run without a shell from the run directory. */
  command: string[];
  timeoutSeconds?: number;
};

type WorkflowTriggers = {
  cron?: string;
  timezone?: string;
  enabled?: boolean;
  // Data-change trigger ("fire when a row matches"). saveWorkflow ignores it;
  // saveWorkflowWithTrigger persists it as a subscription row.
  when?: {
    table: string;
    where?: Record<string, unknown>;
    select?: string[];
    primary_key: string[];
    version_column?: string;
    enabled?: boolean;
    idempotency_key_template?: string;
    acknowledge_mutation_loop?: boolean;
  };
  // OL4 condition trigger ("fire when this value crosses the line").
  // saveWorkflow ignores it; saveWorkflowWithTrigger persists a watcher.
  watch?: {
    query: string;
    value_path: string;
    op: "gt" | "gte" | "lt" | "lte" | "eq" | "ne" | "changed";
    threshold?: unknown;
    cadence_seconds?: number;
    debounce_seconds?: number;
    severity?: "low" | "medium" | "high" | "critical";
  };
};

type WorkflowRecord = {
  id: string;
  orgId: string;
  name: string;
  description: string;
  enabled: boolean;
  status: string;
  goal: string;
  systemPromptOverlay: string;
  steps: WorkflowStep[];
  cron: string | null;
  cronTimezone: string;
  cronEnabled: boolean;
  networkHosts: string[];
  dailyRunBudget: number | null;
  outputContract: Record<string, unknown> | null;
  createdByThreadId: string | null;
  createdByRunId: string | null;
  /** CV1: '' = org layer; a member's personal workflow carries their id. */
  ownerUserId: string;
  /** Stable identity across copy/promote lineage (self for originals). */
  originId: string | null;
  /** The workflow this one was forked/promoted from. */
  parentId: string | null;
  createdAt: Date;
  updatedAt: Date;
};

type SaveWorkflowInput = {
  orgId: string;
  name: string;
  description?: string;
  systemPromptOverlay?: string;
  steps: WorkflowStep[];
  goal?: string;
  triggers?: WorkflowTriggers;
  dailyRunBudget?: number | null;
  outputContract?: Record<string, unknown> | null;
  networkHosts?: string[];
  /** Explicit workflow-native batch shape; null removes batch support. */
  batch?: WorkflowApiBatchDefinition | null;
  createdByThreadId?: string | null;
  createdByRunId?: string | null;
  /** CV1: omit/'' = org layer. */
  ownerUserId?: string;
};

type SaveWorkflowResult = {
  action: "created" | "updated";
  workflow: WorkflowRecord;
};

function toRecord(
  row: typeof workflow_definition.$inferSelect,
): WorkflowRecord {
  return {
    id: row.id,
    orgId: row.org_id,
    name: row.name,
    description: row.description,
    enabled: row.enabled,
    status: row.status,
    goal: row.goal,
    systemPromptOverlay: row.system_prompt_overlay,
    steps: (row.steps as WorkflowStep[]) ?? [],
    cron: row.cron,
    cronTimezone: row.cron_timezone,
    cronEnabled: row.cron_enabled,
    networkHosts: row.network_hosts ?? [],
    dailyRunBudget: row.daily_run_budget,
    outputContract:
      (row.output_contract as Record<string, unknown> | null) ?? null,
    createdByThreadId: row.created_by_thread_id,
    createdByRunId: row.created_by_run_id,
    ownerUserId: row.owner_user_id,
    originId: row.origin_id,
    parentId: row.parent_id,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

async function getWorkflowByOrgName(
  orgId: string,
  name: string,
  ownerUserId = "",
): Promise<WorkflowRecord | null> {
  const rows = await db()
    .select()
    .from(workflow_definition)
    .where(
      and(
        eq(workflow_definition.org_id, orgId),
        eq(workflow_definition.owner_user_id, ownerUserId),
        eq(workflow_definition.name, name),
      ),
    )
    .limit(1);
  return rows[0] ? toRecord(rows[0]) : null;
}

export async function listWorkflows(orgId: string): Promise<WorkflowRecord[]> {
  const rows = await db()
    .select()
    .from(workflow_definition)
    .where(eq(workflow_definition.org_id, orgId))
    .orderBy(desc(workflow_definition.updated_at));
  return rows.map(toRecord);
}

// Removing the definition cascades (via FK ON DELETE CASCADE) to its
// subscriptions/triggers, runs, outputs, and proposed action requests.
// Returns null when no workflow matched (wrong id or cross-org).

export async function saveWorkflow(
  input: SaveWorkflowInput,
): Promise<SaveWorkflowResult> {
  const ownerUserId = input.ownerUserId ?? "";
  const existing = await getWorkflowByOrgName(input.orgId, input.name, ownerUserId);
  const cron = input.triggers?.cron ?? null;
  const cronTimezone = input.triggers?.timezone ?? "UTC";
  const cronEnabled = input.triggers?.enabled ?? true;

  const resolveOutputContract = (
    existingOutputContract: Record<string, unknown> | null,
  ): Record<string, unknown> | null => {
    const base =
      input.outputContract === undefined
        ? existingOutputContract
        : input.outputContract;
    if (input.batch === undefined) return base;
    const next = { ...(base ?? {}) };
    if (input.batch === null) {
      delete next.apiBatch;
    } else {
      next.apiBatch = compileWorkflowApiBatchContract(input.batch);
    }
    return Object.keys(next).length > 0 ? next : null;
  };

  if (existing) {
    const [row] = await db()
      .update(workflow_definition)
      .set({
        description: input.description ?? existing.description,
        system_prompt_overlay:
          input.systemPromptOverlay ?? existing.systemPromptOverlay,
        steps: input.steps,
        goal: input.goal ?? existing.goal,
        cron,
        cron_timezone: cronTimezone,
        cron_enabled: cronEnabled,
        network_hosts: input.networkHosts ?? existing.networkHosts,
        daily_run_budget:
          input.dailyRunBudget === undefined
            ? existing.dailyRunBudget
            : input.dailyRunBudget,
        output_contract: resolveOutputContract(existing.outputContract),
        updated_at: new Date(),
      })
      .where(eq(workflow_definition.id, existing.id))
      .returning();
    const updated = toRecord(row);
    await versionWorkflowDefinition(updated, "Updated");
    return { action: "updated", workflow: updated };
  }

  const [row] = await db()
    .insert(workflow_definition)
    .values({
      org_id: input.orgId,
      owner_user_id: ownerUserId,
      name: input.name,
      description: input.description ?? "",
      system_prompt_overlay: input.systemPromptOverlay ?? "",
      steps: input.steps,
      goal: input.goal ?? "",
      cron,
      cron_timezone: cronTimezone,
      cron_enabled: cronEnabled,
      network_hosts: input.networkHosts ?? [],
      daily_run_budget: input.dailyRunBudget ?? null,
      output_contract: resolveOutputContract(null),
      created_by_thread_id: input.createdByThreadId ?? null,
      created_by_run_id: input.createdByRunId ?? null,
    })
    .returning();
  // origin_id = self for originals (lineage root).
  const [withOrigin] = await db()
    .update(workflow_definition)
    .set({ origin_id: row.id })
    .where(eq(workflow_definition.id, row.id))
    .returning();
  const created = toRecord(withOrigin);
  await versionWorkflowDefinition(created, "Added");
  return { action: "created", workflow: created };
}

async function versionWorkflowDefinition(
  workflow: WorkflowRecord,
  verb: "Added" | "Updated",
): Promise<void> {
  const { insertConfigChangeRow } = await import("../work/config-change");
  await insertConfigChangeRow({
    orgId: workflow.orgId,
    artifactKind: "workflow",
    artifactRef: workflow.name,
    summary: `${verb} workflow: ${workflow.name}`,
    ...(workflow.ownerUserId
      ? { actorUserId: workflow.ownerUserId, scope: "user" as const, userId: workflow.ownerUserId }
      : {}),
  });
}

type WorkflowRunRecord = {
  id: string;
  orgId: string;
  workflowId: string;
  threadId: string;
  workRunId: string;
  triggerKind: "manual" | "cron" | "subscription" | "watcher" | "api";
  triggerPayload: Record<string, unknown>;
  executionMode: "single" | "batch" | null;
  triggerInputPreview: Record<string, unknown> | null;
  triggeredBySubscriptionId: string | null;
  triggeredByOutputId: string | null;
  triggeredByObservationId: string | null;
  chainDepth: number;
  status: string;
  startedAt: Date | null;
  finishedAt: Date | null;
  summary: string | null;
  error: string | null;
  telemetrySummary: Record<string, unknown> | null;
  terminalResult: Record<string, unknown> | null;
  resultArtifactPath: string | null;
  progress: Record<string, unknown>;
  queueAttempts: number;
  admittedAt: Date | null;
  resultExpiresAt: Date | null;
  createdAt: Date;
  updatedAt: Date;
};

function toRunRecord(
  row: typeof workflow_run.$inferSelect,
): WorkflowRunRecord {
  return {
    id: row.id,
    orgId: row.org_id,
    workflowId: row.workflow_id,
    threadId: row.thread_id,
    workRunId: row.work_run_id,
    triggerKind: row.trigger_kind as WorkflowRunRecord["triggerKind"],
    triggerPayload: (row.trigger_payload as Record<string, unknown>) ?? {},
    executionMode:
      row.execution_mode === "single" || row.execution_mode === "batch"
        ? row.execution_mode
        : null,
    triggerInputPreview:
      (row.trigger_input_preview as Record<string, unknown> | null) ?? null,
    triggeredBySubscriptionId: row.triggered_by_subscription_id,
    triggeredByOutputId: row.triggered_by_output_id,
    triggeredByObservationId: row.triggered_by_observation_id,
    chainDepth: row.chain_depth,
    status: row.status,
    startedAt: row.started_at,
    finishedAt: row.finished_at,
    summary: row.summary,
    error: row.error,
    telemetrySummary:
      (row.telemetry_summary as Record<string, unknown> | null) ?? null,
    terminalResult:
      (row.terminal_result as Record<string, unknown> | null) ?? null,
    resultArtifactPath: row.result_artifact_path,
    progress: (row.progress as Record<string, unknown>) ?? {},
    queueAttempts: row.queue_attempts,
    admittedAt: row.admitted_at,
    resultExpiresAt: row.result_expires_at,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

export async function getWorkflowRun(
  orgId: string,
  workflowRunId: string,
): Promise<WorkflowRunRecord | null> {
  const [row] = await db()
    .select()
    .from(workflow_run)
    .where(
      and(eq(workflow_run.org_id, orgId), eq(workflow_run.id, workflowRunId)),
    )
    .limit(1);
  return row ? toRunRecord(row) : null;
}

type RecentOutputSummary = {
  id: string;
  kind: string;
  scope: string | null;
  topic: string | null;
  mood: string | null;
  createdAt: Date;
};

export async function listRecentOutputsByWorkflow(
  orgId: string,
  workflowId: string,
  limit = 100,
): Promise<RecentOutputSummary[]> {
  const rows = await db()
    .select({
      id: workflow_output.id,
      kind: workflow_output.kind,
      scope: workflow_output.scope,
      topic: workflow_output.topic,
      mood: workflow_output.mood,
      created_at: workflow_output.created_at,
      workflow_id: workflow_run.workflow_id,
    })
    .from(workflow_output)
    .innerJoin(
      workflow_run,
      eq(workflow_run.id, workflow_output.workflow_run_id),
    )
    .where(
      and(
        eq(workflow_output.org_id, orgId),
        eq(workflow_run.workflow_id, workflowId),
      ),
    )
    .orderBy(desc(workflow_output.created_at))
    .limit(limit);
  return rows.map((r) => ({
    id: r.id,
    kind: r.kind,
    scope: r.scope,
    topic: r.topic,
    mood: r.mood,
    createdAt: r.created_at,
  }));
}

// ─── data_source helpers ────────────────────────────────────────────────────
// ─── source_change helpers ──────────────────────────────────────────────────
