"use client";

import { Check, Loader2, ShieldCheck, X } from "lucide-react";
import { useEffect, useState } from "react";
import { useBots } from "@/components/chat/useBots";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Disclosure } from "@/components/ui/disclosure";
import { Input } from "@/components/ui/field";
import { createApprovalPasskeyAssertion, sendApproval, type PasskeyAssertionPayload } from "@/lib/passkey";
import { ToolDetail } from "./work-tool-detail";
import type { ApprovalItem, ToolItem } from "./work-types";
import { onChange } from "@/lib/person-events";
import { useSession } from "@/lib/session-client";
import { API_ACTION_KIND, splitActionError } from "@/lib/action-outcome";

type ActionRequestSnapshot = {
  status: string;
  payload: unknown;
  result: ApprovalItem["result"];
  facts: ApprovalItem["facts"];
};

async function fetchActionRequestSnapshot(
  actionRequestId: string,
  actionKind: string,
): Promise<ActionRequestSnapshot | null> {
  const res = await fetch(`/api/v1/action-requests/${actionRequestId}`, {
    cache: "no-store",
  });
  if (!res.ok) return null;
  const body = (await res.json()) as {
    actionRequest?: {
      status?: string;
      payload?: unknown;
      facts?: ApprovalItem["facts"];
      rejectionReason?: string | null;
      failureReason?: string | null;
    };
    executions?: Array<{
      status?: string;
      result?: Record<string, unknown> | null;
      externalRef?: string | null;
      commandOrOperation?: string | null;
      error?: string | null;
    }>;
  };
  const status = body.actionRequest?.status ?? "pending_approval";
  const execution = body.executions?.[0];
  let result: ApprovalItem["result"] = null;
  if (status === "executed") {
    result = {
      type: "action_request_result",
      action_request_id: actionRequestId,
      kind: actionKind,
      status: execution?.status === "partially_applied" || execution?.status === "reconcile_required"
        ? execution.status
        : "succeeded",
      outcome: {
        result: execution?.result ?? null,
        externalRef: execution?.externalRef ?? null,
        commandOrOperation: execution?.commandOrOperation ?? null,
      },
    };
  } else if (status === "failed") {
    result = {
      type: "action_request_result",
      action_request_id: actionRequestId,
      kind: actionKind,
      status: "failed",
      error: body.actionRequest?.failureReason ?? execution?.error ?? "Action execution failed.",
    };
  } else if (status === "rejected") {
    result = {
      type: "action_request_result",
      action_request_id: actionRequestId,
      kind: actionKind,
      status: "rejected",
      ...(body.actionRequest?.rejectionReason
        ? { rejection_reason: body.actionRequest.rejectionReason }
        : {}),
    };
  }
  return { status, result, facts: body.actionRequest?.facts ?? null, payload: body.actionRequest?.payload };
}

export function ActionApprovalRow({
  threadId,
  runId,
  tool,
}: {
  threadId: string;
  runId: string;
  tool: ToolItem;
}) {
  const approval = tool.approval!;
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(false);
  const [rejectMode, setRejectMode] = useState(false);
  const [rejectReason, setRejectReason] = useState("");
  const [localError, setLocalError] = useState<string | null>(null);
  const [localDecision, setLocalDecision] = useState<
    "approve" | "reject" | null
  >(null);
  const [localStatus, setLocalStatus] = useState<string | null>(null);
  const [localResult, setLocalResult] =
    useState<ApprovalItem["result"]>(null);
  const [localFacts, setLocalFacts] = useState<ApprovalItem["facts"]>(null);
  const [payload, setPayload] = useState<unknown>(undefined);
  const [checking, setChecking] = useState(false);
  const [checkedResult, setCheckedResult] = useState<ApprovalItem["result"]>(null);
  const [checkMessage, setCheckMessage] = useState<string | null>(null);
  const session = useSession();

  useEffect(() => {
    if (approval.result) return;
    let cancelled = false;
    const sync = async () => {
      const snapshot = await fetchActionRequestSnapshot(
        approval.actionRequestId,
        approval.actionKind,
      );
      if (cancelled || !snapshot) return;
      setLocalFacts(snapshot.facts);
      setPayload(snapshot.payload);
      setLocalStatus(snapshot.status);
      setLocalResult(snapshot.result);
    };
    void sync();
    // The result of an approved action arrives as an event.
    const stop = onChange(["approvals"], () => void sync());
    return () => {
      cancelled = true;
      stop();
    };
  }, [
    approval.actionKind,
    approval.actionRequestId,
    approval.result,
    localDecision,
  ]);

  const facts = approval.facts ?? localFacts;
  const headline = facts?.headline ?? approvalActionLabel(approval.actionKind);
  const agentText = approval.intent ?? approval.summary;
  const plain = approval.actionKind === API_ACTION_KIND || facts?.plain === true;
  const effectiveResult = checkedResult ?? approval.result ?? localResult;
  const pending =
    approval.decision === "pending_approval" &&
    !effectiveResult &&
    !localDecision &&
    (localStatus === null || localStatus === "pending_approval");
  const processing =
    !effectiveResult &&
    (approval.decision === "auto_approved" ||
      localDecision === "approve" ||
      localStatus === "approved");
  const failed = effectiveResult?.status === "failed";
  const partlyApplied = effectiveResult?.status === "partially_applied";
  const needsReconciliation = effectiveResult?.status === "reconcile_required";
  const rejected = effectiveResult?.status === "rejected";
  const succeeded = effectiveResult?.status === "succeeded";
  const visualStatus = failed || partlyApplied || needsReconciliation
    ? "failed"
    : rejected
      ? "rejected"
      : succeeded
        ? "done"
        : processing
          ? "running"
          : "approval";
  const stateLabel = partlyApplied
    ? "Partly applied"
    : needsReconciliation
      ? "Needs checking"
      : failed
        ? "Failed"
        : rejected
          ? "Rejected"
          : succeeded
            ? "Done"
            : processing
              ? "Running"
              : "Approval required";
  const resultMessage = effectiveResult?.outcome?.result?.message;
  const summary = plain && succeeded
    ? (typeof resultMessage === "string" ? resultMessage : "")
    : plain && !failed && !partlyApplied && !needsReconciliation && !rejected
      ? (facts?.plain ? "" : (agentText ?? ""))
      : partlyApplied
    ? "Some changes were applied. Review the action details before retrying."
    : needsReconciliation
      ? (checkMessage ?? (typeof resultMessage === "string" && resultMessage ? resultMessage : "The outcome is uncertain. Review the action details before retrying."))
      : failed
        ? (splitActionError(effectiveResult?.error).message || "The action failed.")
        : rejected
          ? (effectiveResult?.rejection_reason ?? "The request was rejected.")
          : headline;
  const hasDetail =
    plain ||
    tool.input !== undefined ||
    tool.deltas.length > 0 ||
    tool.end?.result !== undefined ||
    tool.end?.error !== undefined;

  const { reload: reloadBots } = useBots();
  const canCheck = needsReconciliation && session?.role === "admin";

  async function checkAgain() {
    setChecking(true);
    setLocalError(null);
    try {
      const res = await fetch(`/api/v1/action-requests/${approval.actionRequestId}/recheck`, { method: "POST" });
      const body = (await res.json().catch(() => ({}))) as { status?: string; message?: string; error?: string };
      if (!res.ok) {
        setLocalError(body.error ?? "OpenNeko could not check the change. Try again.");
        return;
      }
      if (body.status === "applied" && effectiveResult) {
        setCheckedResult({
          ...effectiveResult,
          status: "succeeded",
          outcome: { ...effectiveResult.outcome, result: { ...(effectiveResult.outcome?.result ?? {}), message: body.message ?? "" } },
        });
        setCheckMessage(null);
        return;
      }
      setCheckMessage(body.message ?? null);
    } catch (e) {
      setLocalError(e instanceof Error ? e.message : String(e));
    } finally {
      setChecking(false);
    }
  }

  async function decide(decision: "approve" | "reject", withPasskey = false) {
    if (!runId) {
      setLocalError("Run not ready yet — try again in a moment.");
      return;
    }
    setBusy(true);
    setLocalError(null);
    try {
      const send = (passkey?: PasskeyAssertionPayload) =>
        fetch(`/api/v1/work/threads/${threadId}/runs/${runId}/approve-action`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            actionRequestId: approval.actionRequestId,
            decision,
            ...(passkey ? { passkey } : {}),
            ...(decision === "reject" && rejectReason
              ? { rejectionReason: rejectReason }
              : {}),
          }),
        });
      const res =
        decision !== "approve"
          ? await send()
          : withPasskey
            ? await send(await createApprovalPasskeyAssertion(approval.actionRequestId))
            : await sendApproval(approval.actionRequestId, send);
      if (!res.ok) {
        if (res.status === 409) {
          const snapshot = await fetchActionRequestSnapshot(
            approval.actionRequestId,
            approval.actionKind,
          );
          if (snapshot) {
            setLocalStatus(snapshot.status);
            setLocalResult(snapshot.result);
            setLocalDecision(decision);
            return;
          }
        }
        const body = (await res.json().catch(() => ({}))) as { error?: string };
        setLocalError(
          body.error ?? `Request failed (${res.status} ${res.statusText})`,
        );
        return;
      }
      const body = (await res.json().catch(() => ({}))) as {
        status?: string;
        decision?: string;
      };
      setLocalStatus(
        body.status ??
          (decision === "approve" ? "approved" : "rejected"),
      );
      setLocalDecision(decision);
      setRejectMode(false);
      reloadBots();
    } catch (e) {
      setLocalError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div
      className={`work-tool-row work-action-row work-action-row-${visualStatus}`}
    >
      <div className="work-tool-row-head work-action-row-head">
        <span
          className={`work-tool-row-icon work-tool-row-icon-${visualStatus}`}
          aria-hidden="true"
        >
          {processing ? (
            <Loader2 className="work-status-spin" size={12} />
          ) : failed || partlyApplied || needsReconciliation || rejected ? (
            <X size={12} />
          ) : succeeded ? (
            <Check size={12} />
          ) : (
            <ShieldCheck size={12} />
          )}
        </span>
        <span className="work-action-row-copy">
          <span className="work-tool-row-name">
            {plain ? headline : approvalActionLabel(approval.actionKind)}
          </span>
          {summary ? <span className="work-tool-row-subtitle">{summary}</span> : null}
        </span>
        <span className={`work-action-row-state is-${visualStatus}`}>
          {stateLabel}
        </span>
        {pending && !rejectMode ? (
          <span className="work-action-row-actions">
            <Button
              size="sm"
              variant="primary"
              disabled={busy}
              onClick={() => void decide("approve")}
            >
              {busy ? "Approving…" : "Approve"}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={busy}
              onClick={() => void decide("approve", true)}
            >
              Approve with passkey
            </Button>
            <Button
              size="sm"
              disabled={busy}
              onClick={() => setRejectMode(true)}
            >
              Reject
            </Button>
          </span>
        ) : null}
        {canCheck ? (
          <span className="work-action-row-actions">
            <Button size="sm" variant="secondary" disabled={checking} onClick={() => void checkAgain()}>
              {checking ? "Checking…" : "Check again"}
            </Button>
          </span>
        ) : null}
        {hasDetail ? (
          <Button
            size="sm"
            variant="ghost"
            className="work-action-row-detail-toggle"
            onClick={() => {
              setOpen((value) => !value);
              if (plain && payload === undefined) {
                void fetchActionRequestSnapshot(approval.actionRequestId, approval.actionKind).then((snapshot) =>
                  setPayload(snapshot?.payload ?? null),
                );
              }
            }}
            aria-expanded={open}
          >
            {open ? "Hide details" : "Details"}
          </Button>
        ) : null}
      </div>

      {facts && (facts.lines.length > 0 || facts.flags.length > 0) && !(plain && !pending) ? (
        <div className="work-action-row-facts grid gap-1 px-3 pb-2 text-ui-caption">
          {facts.flags.length > 0 ? (
            <ul className="m-0 flex list-none flex-wrap gap-1 p-0" aria-label="What is unusual">
              {facts.flags.map((flag) => (
                <li key={flag}><Badge variant="watch">{flag}</Badge></li>
              ))}
            </ul>
          ) : null}
          {facts.lines.length > 0 ? (
            <ul className="m-0 grid list-none gap-0.5 p-0 text-text2">
              {facts.lines.map((line, index) => <li key={index} className="break-words">{line}</li>)}
            </ul>
          ) : null}
        </div>
      ) : null}
      {agentText && !plain ? (
        <p className="work-action-row-agent m-0 px-3 pb-2 text-ui-caption text-text3 break-words">
          The agent&apos;s description: {agentText}
        </p>
      ) : null}

      {pending && rejectMode ? (
        <div className="work-action-row-decision">
          <Input
            type="text"
            placeholder="Reason (optional, shown to the agent)"
            value={rejectReason}
            onChange={(event) => setRejectReason(event.target.value)}
            disabled={busy}
          />
          <div className="work-action-row-actions">
            <Button
              size="sm"
              variant="danger"
              disabled={busy}
              onClick={() => decide("reject")}
            >
              {busy ? "Rejecting…" : "Confirm reject"}
            </Button>
            <Button
              size="sm"
              disabled={busy}
              onClick={() => {
                setRejectMode(false);
                setRejectReason("");
              }}
            >
              Cancel
            </Button>
          </div>
        </div>
      ) : null}

      {localError ? (
        <div className="work-action-row-error">{localError}</div>
      ) : null}

      {open && plain ? (
        <div className="grid gap-2 px-3 pb-3 text-ui-caption text-text2">
          {facts?.lines.length && !pending ? (
            <ul className="m-0 grid list-none gap-0.5 p-0">
              {facts.lines.map((line, index) => <li key={index} className="break-words">{line}</li>)}
            </ul>
          ) : null}
          <Disclosure title="Technical details">
            <ToolDetail
              tool={{
                id: tool.id,
                name: tool.name,
                deltas: [],
                input: payload,
                end: effectiveResult?.outcome?.result
                  ? { type: "tool_end", id: tool.id, result: effectiveResult.outcome.result }
                  : effectiveResult?.error
                    ? { type: "tool_end", id: tool.id, error: effectiveResult.error }
                    : undefined,
              }}
            />
          </Disclosure>
        </div>
      ) : open ? (
        <ToolDetail tool={tool} />
      ) : null}
    </div>
  );
}

function approvalActionLabel(kind: string): string {
  const known: Record<string, string> = {
    web_fetch: "Fetch from web",
    web_search: "Search the web",
    send_slack_message: "Send Slack message",
  };
  if (known[kind]) return known[kind];
  const words = kind
    .replace(/^mcp[_:.-]*/i, "")
    .split(/[_:.-]+/)
    .filter(Boolean);
  if (words.length === 0) return "Run action";
  return words
    .map((word, index) =>
      index === 0
        ? `${word.charAt(0).toUpperCase()}${word.slice(1).toLowerCase()}`
        : word.toLowerCase(),
    )
    .join(" ");
}
