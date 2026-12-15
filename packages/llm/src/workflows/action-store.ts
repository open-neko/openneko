import {
  ADMINISTRATORS_GROUP_SLUG,
  builtinGroupId,
  action_execution,
  action_policy,
  action_request,
  and,
  db,
  desc,
  eq
} from "@neko/db";
type ActionScope = "internal" | "external";

type ActionRequestStatus =
  | "draft"
  | "pending_approval"
  | "approved"
  | "rejected"
  | "expired"
  | "executed"
  | "failed"
  | "cancelled";

type ActionExecutionStatus =
  | "pending"
  | "running"
  | "succeeded"
  | "reconcile_required"
  | "partially_applied"
  | "failed";

type RiskLevel = "low" | "medium" | "high" | "critical";

type ActionPolicyMode =
  | "observe_only"
  | "draft_only"
  | "auto_approve"
  | "approval_required"
  | "never";

type ActionPolicyRecord = {
  id: string;
  orgId: string;
  name: string;
  description: string;
  appliesToKinds: string[];
  appliesToScopes: ActionScope[];
  mode: ActionPolicyMode;
  riskThresholdAutoApprove: RiskLevel | null;
  allowedTargets: Record<string, unknown> | null;
  deniedTargets: Record<string, unknown> | null;
  limits: Record<string, unknown>;
  /** Group whose members may approve; Administrators may always approve. */
  approverGroupId: string | null;
  priority: number;
  enabled: boolean;
  createdByThreadId: string | null;
  createdByRunId: string | null;
  createdAt: Date;
  updatedAt: Date;
};

function toPolicyRecord(
  row: typeof action_policy.$inferSelect,
): ActionPolicyRecord {
  return {
    id: row.id,
    orgId: row.org_id,
    name: row.name,
    description: row.description,
    appliesToKinds: row.applies_to_kinds,
    appliesToScopes: row.applies_to_scopes as ActionScope[],
    mode: row.mode as ActionPolicyMode,
    riskThresholdAutoApprove:
      (row.risk_threshold_auto_approve as RiskLevel | null) ?? null,
    allowedTargets:
      (row.allowed_targets as Record<string, unknown> | null) ?? null,
    deniedTargets:
      (row.denied_targets as Record<string, unknown> | null) ?? null,
    limits: (row.limits as Record<string, unknown>) ?? {},
    approverGroupId: row.approver_group_id ?? null,
    priority: row.priority,
    enabled: row.enabled,
    createdByThreadId: row.created_by_thread_id,
    createdByRunId: row.created_by_run_id,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

type CreateActionPolicyInput = Omit<
  ActionPolicyRecord,
  "id" | "createdAt" | "updatedAt" | "createdByThreadId" | "createdByRunId" | "approverGroupId"
> & {
  approverGroupId?: string | null;
  /** Convenience for seeds and tools: "admin" means the Administrators group. */
  approverRole?: "admin" | null;
  createdByThreadId?: string | null;
  createdByRunId?: string | null;
};

export async function createActionPolicy(
  input: CreateActionPolicyInput,
): Promise<ActionPolicyRecord> {
  const approverGroupId =
    input.approverGroupId !== undefined
      ? input.approverGroupId
      : input.approverRole === "admin"
        ? await builtinGroupId(input.orgId, ADMINISTRATORS_GROUP_SLUG)
        : null;
  const [row] = await db()
    .insert(action_policy)
    .values({
      org_id: input.orgId,
      name: input.name,
      description: input.description,
      applies_to_kinds: input.appliesToKinds,
      applies_to_scopes: input.appliesToScopes,
      mode: input.mode,
      risk_threshold_auto_approve: input.riskThresholdAutoApprove,
      allowed_targets: input.allowedTargets,
      denied_targets: input.deniedTargets,
      limits: input.limits,
      approver_group_id: approverGroupId,
      priority: input.priority,
      enabled: input.enabled,
      created_by_thread_id: input.createdByThreadId ?? null,
      created_by_run_id: input.createdByRunId ?? null,
    })
    .returning();
  return toPolicyRecord(row);
}

type ActionRequestRecord = {
  id: string;
  orgId: string;
  /** SEC5: the human principal + agent backend, snapshotted at creation. */
  actorUserId: string | null;
  actorRole: string | null;
  actorBackend: string | null;
  workflowRunId: string | null;
  triggeredByObservationId: string | null;
  policyId: string | null;
  scope: ActionScope;
  kind: string;
  target: string | null;
  payload: Record<string, unknown>;
  riskLevel: RiskLevel | null;
  status: ActionRequestStatus;
  summary: string | null;
  /**
   * Agent's natural-language framing of *why* this action was
   * requested — populated for ask-mode requests so the inline
   * approval card in /work has a human-authored headline. Null
   * for auto-mode and pre-intent legacy rows.
   */
  intent: string | null;
  /** Agent-estimated, server-clamped minutes of human effort saved. */
  minutesSaved: number | null;
  minutesSavedBasis: string | null;
  /**
   * /work run id this request was emitted from. Lets the worker's
   * runActionExecute emit an action_request_result event into the
   * same run so the chat UI can render the outcome inline. Null
   * for workflow-runner-emitted requests.
   */
  workRunId: string | null;
  requestedByRunId: string | null;
  approvedByUserId: string | null;
  approvedAt: Date | null;
  rejectionReason: string | null;
  failureReason: string | null;
  createdAt: Date;
  updatedAt: Date;
};

function toRequestRecord(
  row: typeof action_request.$inferSelect,
): ActionRequestRecord {
  return {
    id: row.id,
    orgId: row.org_id,
    actorUserId: row.actor_user_id,
    actorRole: row.actor_role,
    actorBackend: row.actor_backend,
    workflowRunId: row.workflow_run_id,
    triggeredByObservationId: row.triggered_by_observation_id,
    policyId: row.policy_id,
    scope: row.scope as ActionScope,
    kind: row.kind,
    target: row.target,
    payload: (row.payload as Record<string, unknown>) ?? {},
    riskLevel: (row.risk_level as RiskLevel | null) ?? null,
    status: row.status as ActionRequestStatus,
    summary: row.summary,
    intent: row.intent ?? null,
    minutesSaved: row.minutes_saved ?? null,
    minutesSavedBasis: row.minutes_saved_basis ?? null,
    workRunId: row.work_run_id ?? null,
    requestedByRunId: row.requested_by_run_id,
    approvedByUserId: row.approved_by_user_id,
    approvedAt: row.approved_at,
    rejectionReason: row.rejection_reason,
    failureReason: row.failure_reason,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

export async function getActionRequest(
  orgId: string,
  id: string,
): Promise<ActionRequestRecord | null> {
  const rows = await db()
    .select()
    .from(action_request)
    .where(and(eq(action_request.org_id, orgId), eq(action_request.id, id)))
    .limit(1);
  return rows[0] ? toRequestRecord(rows[0]) : null;
}

type ListActionRequestsOptions = {
  orgId: string;
  status?: ActionRequestStatus;
  workflowRunId?: string;
  limit?: number;
};

export async function listActionRequests(
  opts: ListActionRequestsOptions,
): Promise<ActionRequestRecord[]> {
  const filters = [eq(action_request.org_id, opts.orgId)];
  if (opts.status) filters.push(eq(action_request.status, opts.status));
  if (opts.workflowRunId)
    filters.push(eq(action_request.workflow_run_id, opts.workflowRunId));
  const rows = await db()
    .select()
    .from(action_request)
    .where(and(...filters))
    .orderBy(desc(action_request.created_at))
    .limit(opts.limit ?? 100);
  return rows.map(toRequestRecord);
}

type ActionExecutionRecord = {
  id: string;
  orgId: string;
  actionRequestId: string;
  changesetId: string | null;
  executor: string;
  commandOrOperation: string | null;
  payload: Record<string, unknown> | null;
  result: Record<string, unknown> | null;
  externalRef: string | null;
  status: ActionExecutionStatus;
  error: string | null;
  startedAt: Date | null;
  finishedAt: Date | null;
  createdAt: Date;
};

function toExecutionRecord(
  row: typeof action_execution.$inferSelect,
): ActionExecutionRecord {
  return {
    id: row.id,
    orgId: row.org_id,
    actionRequestId: row.action_request_id,
    changesetId: row.changeset_id,
    executor: row.executor,
    commandOrOperation: row.command_or_operation,
    payload: (row.payload as Record<string, unknown> | null) ?? null,
    result: (row.result as Record<string, unknown> | null) ?? null,
    externalRef: row.external_ref,
    status: row.status as ActionExecutionStatus,
    error: row.error,
    startedAt: row.started_at,
    finishedAt: row.finished_at,
    createdAt: row.created_at,
  };
}

export async function listActionExecutions(
  actionRequestId: string,
): Promise<ActionExecutionRecord[]> {
  const rows = await db()
    .select()
    .from(action_execution)
    .where(eq(action_execution.action_request_id, actionRequestId))
    .orderBy(desc(action_execution.created_at));
  return rows.map(toExecutionRecord);
}
