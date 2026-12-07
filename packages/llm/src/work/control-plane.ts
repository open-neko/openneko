import { enqueueActionExecute } from "@neko/db/jobs";
import { holds } from "@neko/db";
import { actionKindIsGranted, entitlementActorForRun, runWorkflowFilter } from "./entitlement-scope";
import {
  createActionRequest,
  getActionRequest,
  listActionExecutions,
  listAllPolicies,
  listEnabledPolicies,
  upsertActionPolicyByName,
  type ActionPolicyRecord,
  type CreateActionPolicyInput,
  type UpsertActionPolicyResult,
} from "../workflows/action-store";
import type { ActionExecutionOutcome } from "../workflows/action-executor";
import { evaluateActionPolicy } from "../workflows/policy-engine";
import { withActionTargets } from "../workflows/action-targets";
import {
  saveWorkflowWithTrigger,
  withBotChatOwner,
  type SaveWorkflowWithTriggerResult,
} from "../workflows/save-workflow-with-trigger";
import {
  deleteWorkflow,
  emitWorkflowOutput,
  listSubscriptionsByWorkflow,
  getWorkflow,
  listWorkflows,
  type SaveWorkflowInput,
  type WorkflowRecord,
  type WorkflowOutputInput,
  type WorkflowOutputRecord,
} from "../workflows/store";
import {
  rememberWorkMemory,
  searchWorkMemoryByContext,
  updateWorkMemoryForRun,
} from "./memory";
import {
  queryFileTablesForRun,
  readFileForRun,
  searchFilesForRun,
  type FileReadForRunArgs,
  type FileSearchForRunArgs,
  type FileSqlForRunArgs,
} from "./files";
import type { FileReadResult, FileSearchResult, FileSqlResult } from "../files/client";
import { dataAccess } from "../data-access";
import type {
  CallToolResult,
  Tool,
} from "@modelcontextprotocol/sdk/types.js";

type PolicyRequestSubject = Parameters<typeof evaluateActionPolicy>[0];
type PolicyDecision = ReturnType<typeof evaluateActionPolicy>;
type CreateActionRequestInput = Parameters<typeof createActionRequest>[0];
type RememberWorkMemoryInput = Parameters<typeof rememberWorkMemory>[0];
type UpdateWorkMemoryInput = Parameters<typeof updateWorkMemoryForRun>[0];
type WorkMemorySearchArgs = Parameters<typeof searchWorkMemoryByContext>[0];
type WorkMemorySearchResult = Awaited<
  ReturnType<typeof searchWorkMemoryByContext>
>[number];

/**
 * JSON-safe view of a control-plane result: what a value looks like after a
 * broker HTTP hop (Dates become ISO strings, undefined drops). The in-process
 * impl applies the same transform so both paths return identical shapes.
 */
export type Wire<T> = T extends Date
  ? string
  : T extends Array<infer U>
    ? Array<Wire<U>>
    : T extends object
      ? { [K in keyof T]: Wire<T[K]> }
      : T;

function toWire<T>(value: T): Wire<T> {
  return JSON.parse(JSON.stringify(value ?? null)) as Wire<T>;
}

export type WorkflowListEntry = Wire<WorkflowRecord> & {
  /** Enabled source_change trigger filter, if any. */
  when: Record<string, unknown> | null;
};

export type WaitForActionExecutionResult =
  | {
      status: "succeeded";
      outcome: ActionExecutionOutcome;
    }
  | {
      status: "failed";
      error: string;
    }
  | {
      status: "timeout";
    };

/** The payload lets kinds with a target spec match their real targets. */
export type PolicyEvaluationInput = { orgId: string; payload?: Record<string, unknown> | null } & PolicyRequestSubject;

/**
 * The narrow control-plane surface an agent turn touches: policy eval,
 * action-request create + enqueue, the two memory ops, and the builder
 * tools' workflow/rule saves and lists. In-process today (direct DB/pg-boss).
 * The agent-sandbox path (Phase 2) injects an HTTP impl backed by the broker,
 * so the sandbox never holds DB creds or the pg-boss connection — the worker
 * stays the only gateway to those.
 */
export interface AgentControlPlane {
  evaluateActionPolicy(
    input: PolicyEvaluationInput,
  ): Promise<PolicyDecision>;
  createActionRequest(input: CreateActionRequestInput): Promise<{ id: string; status: string }>;
  enqueueActionExecute(input: {
    orgId: string;
    actionRequestId: string;
  }): Promise<void>;
  /**
   * Wait for a worker-owned action adapter to finish without exposing the
   * worker or database to the agent sandbox. Auto-mode read actions use this
   * so their actual result returns to the model in the same tool call.
   */
  waitForActionExecution(input: {
    orgId: string;
    actionRequestId: string;
    timeoutMs?: number;
  }): Promise<WaitForActionExecutionResult>;
  rememberWorkMemory(input: RememberWorkMemoryInput): Promise<{ id: string }>;
  updateWorkMemory(input: UpdateWorkMemoryInput): Promise<{ id: string }>;
  searchSkillsForRun(input: {
    orgId: string;
    runId: string;
    query: string;
    limit?: number;
  }): Promise<Array<{ name: string; score: number }>>;
  searchWorkMemoryByContext(
    args: WorkMemorySearchArgs,
  ): Promise<WorkMemorySearchResult[]>;
  searchFilesForRun(args: FileSearchForRunArgs): Promise<FileSearchResult>;
  readFileForRun(args: FileReadForRunArgs): Promise<FileReadResult>;
  queryFileTablesForRun(args: FileSqlForRunArgs): Promise<FileSqlResult>;
  queryGraphjinRead(input: {
    orgId: string;
    /** Trusted work-run binding used to mint the same actor identity as chat. */
    runId?: string | null;
    query: string;
    variables?: Record<string, unknown>;
    operationName?: string;
  }): Promise<{
    data: unknown;
    errors?: Array<{ message: string; path?: (string | number)[] }>;
  }>;
  /** Complete caller-visible tool catalog from the configured GraphJin MCP. */
  listGraphjinTools(input: {
    orgId: string;
    runId?: string | null;
  }): Promise<Tool[]>;
  /** Invoke one caller-visible GraphJin MCP tool with its native arguments. */
  callGraphjinTool(input: {
    orgId: string;
    runId?: string | null;
    name: string;
    arguments?: Record<string, unknown>;
  }): Promise<CallToolResult>;
  saveWorkflowWithTrigger(
    input: SaveWorkflowInput,
  ): Promise<Wire<SaveWorkflowWithTriggerResult>>;
  emitWorkflowOutput(
    input: WorkflowOutputInput,
  ): Promise<Wire<WorkflowOutputRecord>>;
  listWorkflowsWithTriggers(input: {
    orgId: string;
    limit?: number;
    runId?: string | null;
  }): Promise<{ total: number; workflows: WorkflowListEntry[] }>;
  /**
   * Hard-delete a workflow and its dependents (triggers, runs, outputs,
   * proposed actions cascade via FK). Org-scoped: `found: false` when the id
   * doesn't belong to the org. Mirrors `DELETE /api/v1/workflows/[id]`.
   */
  deleteWorkflow(input: {
    orgId: string;
    workflowId: string;
    runId?: string | null;
  }): Promise<{ found: boolean; name: string | null }>;
  upsertActionPolicyByName(
    input: CreateActionPolicyInput,
  ): Promise<Wire<UpsertActionPolicyResult>>;
  listActionPolicies(input: {
    orgId: string;
    limit?: number;
  }): Promise<{ total: number; policies: Array<Wire<ActionPolicyRecord>> }>;
  /** ADM1: the org's users (id, email, role, disabled). */
  listGroups(input: { orgId: string }): Promise<{
    groups: Array<{
      id: string;
      slug: string;
      name: string;
      kind: string;
      memberCount: number;
      members: Array<{ userId: string; email: string; sources: string[] }>;
      grants: Array<{ itemType: string; itemId: string }>;
      dataAccess: Array<{ id: string; source: string; table: string; columns: string[]; rowFilter: unknown }>;
    }>;
    idpRules: Array<{ id: string; idpGroupName: string; ssoGroupId: string; userGroupId: string; userGroupName: string }>;
    groupDataAccessEnabled: boolean;
  }>;
  listUsers(input: { orgId: string }): Promise<{
    users: Array<{
      id: string;
      email: string;
      name: string | null;
      role: string;
      disabledAt: string | null;
      lastLoginAt: string | null;
      groupIds?: string[];
    }>;
    groups?: Array<{
      id: string;
      provider: string;
      tenantId: string;
      externalId: string;
      displayName: string | null;
      active: boolean;
    }>;
  }>;
  /**
   * ADM2: the org's data-source registry. Connection URLs are reduced to
   * hostnames — credentials never enter model context.
   */
  listDataSources(input: { orgId: string }): Promise<{
    sources: Array<{
      id: string;
      name: string;
      label: string | null;
      kind: string;
      authMode: string;
      isDefault: boolean;
      enabled: boolean;
      host: string | null;
      hasMcp: boolean;
    }>;
  }>;
  /**
   * ADM4: the audit trail, for ADMIN runs only — the requesting run's
   * K1 actor is checked server-side (the sandbox is never trusted to
   * assert its own role). Member/service runs get denied: true.
   */
  listAuditTrail(input: { orgId: string; runId?: string | null; limit?: number }): Promise<{
    denied?: boolean;
    requests?: Array<{
      id: string;
      kind: string;
      target: string | null;
      status: string;
      scope: string;
      summary: string | null;
      actorUserId: string | null;
      actorRole: string | null;
      actorBackend: string | null;
      createdAt: string;
    }>;
    alerts?: Array<{
      id: string;
      kind: string;
      subject: string;
      observed: number;
      threshold: number;
      windowSeconds: number;
      acknowledgedAt: string | null;
      createdAt: string;
    }>;
    gatewaySummary?: Array<{
      runId: string | null;
      backend: string | null;
      actorRole: string | null;
      calls: number;
    }>;
  }>;
  /** ADM5: channel workspaces (CH2) + identities (CH3) for chat-first channel management. */
  listChannels(input: { orgId: string }): Promise<{
    workspaces: Array<{
      channelPlugin: string;
      workspaceId: string;
      createdAt: string | null;
    }>;
    identities: Array<{
      id: string;
      channelPlugin: string;
      workspaceId: string;
      channelUserId: string;
      displayName: string | null;
      email: string | null;
      status: string;
      appUserId: string | null;
      firstSeenAt: string | null;
      verifiedAt: string | null;
    }>;
  }>;
}

export class InProcessControlPlane implements AgentControlPlane {
  async evaluateActionPolicy(
    input: PolicyEvaluationInput,
  ): Promise<PolicyDecision> {
    const { orgId, payload, ...subject } = input;
    const policies = await listEnabledPolicies(orgId);
    return evaluateActionPolicy(await withActionTargets(orgId, subject, payload), policies);
  }

  async createActionRequest(
    input: CreateActionRequestInput,
  ): Promise<{ id: string; status: string }> {
    if (input.kind === "source_config_admin") {
      throw new Error("An admin makes this change in Admin settings, GraphJin config.");
    }
    if (input.workRunId && (await actionKindIsGranted(input.orgId, input.kind, input.scope))) {
      const actor = await entitlementActorForRun(input.orgId, input.workRunId);
      if (!actor || !(await holds(actor, "action", input.kind)).allowed) {
        throw new Error(`action ${input.kind} is not available to this run`);
      }
    }
    const request = await createActionRequest(input);
    return { id: request.id, status: request.status };
  }

  async enqueueActionExecute(input: {
    orgId: string;
    actionRequestId: string;
  }): Promise<void> {
    await enqueueActionExecute(input);
  }

  async waitForActionExecution(input: {
    orgId: string;
    actionRequestId: string;
    timeoutMs?: number;
  }): Promise<WaitForActionExecutionResult> {
    const timeoutMs = Math.min(
      Math.max(input.timeoutMs ?? 45_000, 1_000),
      120_000,
    );
    const deadline = Date.now() + timeoutMs;

    while (Date.now() < deadline) {
      const request = await getActionRequest(
        input.orgId,
        input.actionRequestId,
      );
      if (!request) {
        return {
          status: "failed",
          error: "Action request disappeared before execution completed.",
        };
      }

      if (request.status === "executed") {
        const [execution] = await listActionExecutions(request.id);
        if (execution?.status === "partially_applied" || execution?.status === "reconcile_required") {
          return {
            status: "failed",
            error: execution.status === "partially_applied"
              ? "The action was partly applied. Review its details before any retry."
              : "The action outcome needs reconciliation. Review its details before any retry.",
          };
        }
        return {
          status: "succeeded",
          outcome: {
            result: execution?.result ?? null,
            externalRef: execution?.externalRef ?? null,
            commandOrOperation: execution?.commandOrOperation ?? null,
          },
        };
      }

      if (request.status === "failed" || request.status === "rejected") {
        const [execution] = await listActionExecutions(request.id);
        return {
          status: "failed",
          error:
            execution?.error ??
            request.rejectionReason ??
            (request.status === "rejected"
              ? "Action request was rejected."
              : "Action execution failed."),
        };
      }

      await new Promise((resolve) => setTimeout(resolve, 250));
    }

    return { status: "timeout" };
  }

  async rememberWorkMemory(
    input: RememberWorkMemoryInput,
  ): Promise<{ id: string }> {
    const memory = await rememberWorkMemory(input);
    return { id: memory.id };
  }

  async updateWorkMemory(
    input: UpdateWorkMemoryInput,
  ): Promise<{ id: string }> {
    const memory = await updateWorkMemoryForRun(input);
    return { id: memory.id };
  }

  async searchWorkMemoryByContext(
    args: WorkMemorySearchArgs,
  ): Promise<WorkMemorySearchResult[]> {
    return searchWorkMemoryByContext(args);
  }

  async searchSkillsForRun(input: {
    orgId: string;
    runId: string;
    query: string;
    limit?: number;
  }): Promise<Array<{ name: string; score: number }>> {
    const { searchSkillsForRun } = await import("./skill-index");
    return searchSkillsForRun(input);
  }

  async searchFilesForRun(args: FileSearchForRunArgs): Promise<FileSearchResult> {
    return searchFilesForRun(args);
  }

  async readFileForRun(args: FileReadForRunArgs): Promise<FileReadResult> {
    return readFileForRun(args);
  }

  async queryFileTablesForRun(args: FileSqlForRunArgs): Promise<FileSqlResult> {
    return queryFileTablesForRun(args);
  }

  async queryGraphjinRead(input: {
    orgId: string;
    runId?: string | null;
    query: string;
    variables?: Record<string, unknown>;
    operationName?: string;
  }) {
    return dataAccess.query(input);
  }

  async listGraphjinTools(input: { orgId: string; runId?: string | null }): Promise<Tool[]> {
    return dataAccess.listTools(input);
  }

  async callGraphjinTool(input: {
    orgId: string;
    runId?: string | null;
    name: string;
    arguments?: Record<string, unknown>;
  }): Promise<CallToolResult> {
    return dataAccess.callTool(input);
  }

  async saveWorkflowWithTrigger(
    rawInput: SaveWorkflowInput,
  ): Promise<Wire<SaveWorkflowWithTriggerResult>> {
    const input = await withBotChatOwner(rawInput);
    if (input.createdByRunId) {
      const owner = input.ownerUserId ?? "";
      const existing = (await listWorkflows(input.orgId)).find((w) => w.name === input.name && w.ownerUserId === owner);
      if (existing && !(await runWorkflowFilter(input.orgId, input.createdByRunId))(existing)) {
        throw new Error(`A workflow named "${input.name}" exists and this run cannot change it. Choose another name.`);
      }
    }
    return toWire(await saveWorkflowWithTrigger(input));
  }

  async emitWorkflowOutput(
    input: WorkflowOutputInput,
  ): Promise<Wire<WorkflowOutputRecord>> {
    return toWire(await emitWorkflowOutput(input));
  }

  async listWorkflowsWithTriggers(input: {
    orgId: string;
    limit?: number;
    runId?: string | null;
  }): Promise<{ total: number; workflows: WorkflowListEntry[] }> {
    const visible = await runWorkflowFilter(input.orgId, input.runId);
    const all = (await listWorkflows(input.orgId)).filter(visible);
    const slice = all.slice(0, input.limit ?? 50);
    const triggers = await Promise.all(
      slice.map((w) => listSubscriptionsByWorkflow(input.orgId, w.id)),
    );
    return {
      total: all.length,
      workflows: slice.map((w, i) => {
        const dataTrigger = triggers[i].find(
          (s) => s.sourceKind === "source_change" && s.enabled,
        );
        return { ...toWire(w), when: dataTrigger ? dataTrigger.filter : null };
      }),
    };
  }

  async deleteWorkflow(input: {
    orgId: string;
    workflowId: string;
    runId?: string | null;
  }): Promise<{ found: boolean; name: string | null }> {
    const target = await getWorkflow(input.orgId, input.workflowId);
    if (!target || !(await runWorkflowFilter(input.orgId, input.runId))(target)) {
      return { found: false, name: null };
    }
    const deleted = await deleteWorkflow(input.orgId, input.workflowId);
    return { found: deleted !== null, name: deleted?.name ?? null };
  }

  async upsertActionPolicyByName(
    input: CreateActionPolicyInput,
  ): Promise<Wire<UpsertActionPolicyResult>> {
    return toWire(await upsertActionPolicyByName(input));
  }

  async listActionPolicies(input: {
    orgId: string;
    limit?: number;
  }): Promise<{ total: number; policies: Array<Wire<ActionPolicyRecord>> }> {
    const all = await listAllPolicies(input.orgId);
    return {
      total: all.length,
      policies: all.slice(0, input.limit ?? 50).map((p) => toWire(p)),
    };
  }

  async listGroups(input: { orgId: string }) {
    const {
      getGroupGrantsEnabled,
      listDataAccessRules,
      listGroupItemGrants,
      listGroupMembers,
      listIdpGroupRules,
      listUserGroups,
    } = await import("@neko/db");
    const [groups, idpRules, rules, enabled] = await Promise.all([
      listUserGroups(input.orgId),
      listIdpGroupRules(input.orgId),
      listDataAccessRules(input.orgId),
      getGroupGrantsEnabled(input.orgId),
    ]);
    return {
      groups: await Promise.all(
        groups.map(async (group) => ({
          id: group.id,
          slug: group.slug,
          name: group.name,
          kind: group.kind,
          memberCount: group.memberCount,
          members: group.slug === "everyone"
            ? []
            : (await listGroupMembers(input.orgId, group.id)).map((m) => ({ userId: m.userId, email: m.email, sources: m.sources })),
          grants: (await listGroupItemGrants(input.orgId, group.id)).map((g) => ({ itemType: g.itemType, itemId: g.itemId })),
          dataAccess: rules
            .filter((r) => r.groupId === group.id)
            .map((r) => ({ id: r.id, source: r.source, table: r.tableSchema ? `${r.tableSchema}.${r.tableName}` : r.tableName, columns: r.columns, rowFilter: r.rowFilter })),
        })),
      ),
      idpRules: idpRules.map((r) => ({ id: r.id, idpGroupName: r.idpGroupName, ssoGroupId: r.ssoGroupId, userGroupId: r.userGroupId, userGroupName: r.userGroupName })),
      groupDataAccessEnabled: enabled,
    };
  }

  async listUsers(input: { orgId: string }) {
    const {
      administratorUserIds,
      app_user,
      db,
      eq,
      sso_group,
      sso_group_membership,
    } = await import("@neko/db");
    const administrators = await administratorUserIds(input.orgId);
    const rows = await db()
      .select({
        id: app_user.id,
        email: app_user.email,
        name: app_user.name,
        disabledAt: app_user.disabled_at,
        lastLoginAt: app_user.last_login_at,
      })
      .from(app_user)
      .where(eq(app_user.org_id, input.orgId));
    const [groups, memberships] = await Promise.all([
      db()
        .select({
          id: sso_group.id,
          provider: sso_group.provider,
          tenantId: sso_group.tenant_id,
          externalId: sso_group.external_id,
          displayName: sso_group.display_name,
          active: sso_group.active,
        })
        .from(sso_group)
        .where(eq(sso_group.org_id, input.orgId)),
      db()
        .select({
          userId: sso_group_membership.user_id,
          groupId: sso_group_membership.group_id,
        })
        .from(sso_group_membership)
        .where(eq(sso_group_membership.org_id, input.orgId)),
    ]);
    return {
      users: rows.map((r) => ({
        ...r,
        role: administrators.has(r.id) ? "admin" : "member",
        disabledAt: r.disabledAt?.toISOString() ?? null,
        lastLoginAt: r.lastLoginAt?.toISOString() ?? null,
        groupIds: memberships
          .filter((membership) => membership.userId === r.id)
          .map((membership) => membership.groupId),
      })),
      groups,
    };
  }

  async listDataSources(input: { orgId: string }) {
    const { data_source, db, eq } = await import("@neko/db");
    const rows = await db()
      .select()
      .from(data_source)
      .where(eq(data_source.org_id, input.orgId));
    return {
      sources: rows.map((r) => ({
        id: r.id,
        name: r.name,
        label: r.label,
        kind: r.kind,
        authMode: r.auth_mode,
        isDefault: r.is_default,
        enabled: r.enabled,
        host: hostnameOf(r.graphql_url),
        hasMcp: Boolean(r.mcp_url),
      })),
    };
  }

  async listAuditTrail(input: {
    orgId: string;
    runId?: string | null;
    limit?: number;
  }) {
    const {
      action_request,
      behavior_alert,
      control_plane_audit,
      and,
      db,
      desc,
      eq,
      gte,
      sql,
      work_run,
    } = await import("@neko/db");
    // Server-side admin gate on the REQUESTING run's K1 actor.
    if (!input.runId) return { denied: true };
    const [run] = await db()
      .select({ role: work_run.actor_role })
      .from(work_run)
      .where(eq(work_run.id, input.runId))
      .limit(1);
    if (run?.role !== "admin") return { denied: true };

    const limit = Math.min(Math.max(input.limit ?? 50, 1), 200);
    const requests = await db()
      .select()
      .from(action_request)
      .where(eq(action_request.org_id, input.orgId))
      .orderBy(desc(action_request.created_at))
      .limit(limit);
    const alerts = await db()
      .select()
      .from(behavior_alert)
      .where(eq(behavior_alert.org_id, input.orgId))
      .orderBy(desc(behavior_alert.created_at))
      .limit(limit);
    const daySince = new Date(Date.now() - 24 * 60 * 60 * 1000);
    const gateway = await db()
      .select({
        runId: control_plane_audit.run_id,
        backend: control_plane_audit.backend,
        actorRole: control_plane_audit.actor_role,
        calls: sql<number>`count(*)::int`,
      })
      .from(control_plane_audit)
      .where(
        and(
          eq(control_plane_audit.org_id, input.orgId),
          gte(control_plane_audit.created_at, daySince),
        ),
      )
      .groupBy(
        control_plane_audit.run_id,
        control_plane_audit.backend,
        control_plane_audit.actor_role,
      )
      .orderBy(sql`count(*) desc`)
      .limit(limit);

    return {
      requests: requests.map((r) => ({
        id: r.id,
        kind: r.kind,
        target: r.target,
        status: r.status,
        scope: r.scope,
        summary: r.summary,
        actorUserId: r.actor_user_id,
        actorRole: r.actor_role,
        actorBackend: r.actor_backend,
        createdAt: r.created_at.toISOString(),
      })),
      alerts: alerts.map((a) => ({
        id: a.id,
        kind: a.kind,
        subject: a.subject,
        observed: a.observed,
        threshold: a.threshold,
        windowSeconds: a.window_seconds,
        acknowledgedAt: a.acknowledged_at?.toISOString() ?? null,
        createdAt: a.created_at.toISOString(),
      })),
      gatewaySummary: gateway,
    };
  }

  async listChannels(input: { orgId: string }) {
    const { channel_identity, channel_workspace, db, eq } = await import(
      "@neko/db"
    );
    const workspaces = await db()
      .select({
        channelPlugin: channel_workspace.channel_plugin,
        workspaceId: channel_workspace.workspace_id,
        createdAt: channel_workspace.created_at,
      })
      .from(channel_workspace)
      .where(eq(channel_workspace.org_id, input.orgId));
    const identities = await db()
      .select({
        id: channel_identity.id,
        channelPlugin: channel_identity.channel_plugin,
        workspaceId: channel_identity.workspace_id,
        channelUserId: channel_identity.channel_user_id,
        displayName: channel_identity.display_name,
        email: channel_identity.email,
        status: channel_identity.status,
        appUserId: channel_identity.app_user_id,
        firstSeenAt: channel_identity.first_seen_at,
        verifiedAt: channel_identity.verified_at,
      })
      .from(channel_identity)
      .where(eq(channel_identity.org_id, input.orgId));
    return {
      workspaces: workspaces.map((w) => ({
        ...w,
        createdAt: w.createdAt?.toISOString() ?? null,
      })),
      identities: identities.map((i) => ({
        ...i,
        firstSeenAt: i.firstSeenAt?.toISOString() ?? null,
        verifiedAt: i.verifiedAt?.toISOString() ?? null,
      })),
    };
  }
}

function hostnameOf(url: string | null): string | null {
  if (!url) return null;
  try {
    return new URL(url).hostname;
  } catch {
    return null;
  }
}

export const inProcessControlPlane: AgentControlPlane = new InProcessControlPlane();
