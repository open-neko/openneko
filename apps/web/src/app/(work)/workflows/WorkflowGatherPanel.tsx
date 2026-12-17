"use client";

import { useCallback, useEffect, useState } from "react";
import { Badge, type BadgeVariant } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Disclosure } from "@/components/ui/disclosure";

type GatherCall = { id: string; tool: string; input: unknown };

type GatherRun = { run: string; status: string; dataCalls: number; planned: number; failed: number };

type GatherAssumption = { text: string; review: "pending" | "confirmed" | "rejected" | "stale" };

const REVIEW_LABEL: Record<GatherAssumption["review"], string> = {
  pending: "Waits for an admin",
  confirmed: "Confirmed",
  rejected: "Rejected",
  stale: "Replaced",
};

type WorkflowGather = {
  installOn: boolean;
  enabled: boolean;
  status: "none" | "trial" | "active" | "rejected";
  learning: boolean;
  calls: GatherCall[];
  assumptions: GatherAssumption[];
  hasScript: boolean;
  lastError: string | null;
  baselineReadCalls: number | null;
  recentRuns: GatherRun[];
};

function badge(g: WorkflowGather): { label: string; variant: BadgeVariant } {
  if (!g.installOn || !g.enabled) return { label: "Off", variant: "muted" };
  if (g.status === "active") return { label: "In use", variant: "live" };
  if (g.status === "trial") return { label: "Under test", variant: "watch" };
  if (g.learning) return { label: "Learning", variant: "watch" };
  return { label: "Not learned yet", variant: "muted" };
}

function readCalls(n: number): string {
  return n === 1 ? "1 read call" : `${n} read calls`;
}

export function describeGather(g: WorkflowGather): string {
  if (!g.installOn) return "This install has the learning switched off.";
  if (!g.enabled) return "The agent gathers the data itself on every run.";
  if (g.status === "active" || g.status === "trial") {
    const start =
      g.status === "active"
        ? `OpenNeko runs ${readCalls(g.calls.length)} before the agent starts.`
        : `OpenNeko tests ${readCalls(g.calls.length)} on the next runs.`;
    const script = g.hasScript ? " A learned script then computes the figures." : "";
    const last = g.recentRuns.at(-1);
    if (g.baselineReadCalls == null || !last) return start + script;
    return `${start}${script} Earlier runs made about ${readCalls(Math.round(g.baselineReadCalls))} each. In the last run the agent made ${last.dataCalls} more.`;
  }
  if (g.learning) return "OpenNeko reads the recent runs to learn which data this workflow needs.";
  if (g.status === "rejected") {
    return "The last learned calls did not work, so the agent gathers the data itself. OpenNeko tries again after later runs.";
  }
  return "After three runs, OpenNeko learns which data this workflow reads and gets it before the agent starts.";
}

export function WorkflowGatherPanel({ workflowId }: { workflowId: string }) {
  const [gather, setGather] = useState<WorkflowGather | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    const response = await fetch(`/api/v1/workflows/${workflowId}/gather`, { cache: "no-store" });
    if (response.ok) setGather((await response.json()) as WorkflowGather);
  }, [workflowId]);

  useEffect(() => {
    const timer = window.setTimeout(() => void load(), 0);
    return () => window.clearTimeout(timer);
  }, [load]);

  const toggle = async (enabled: boolean) => {
    setBusy(true);
    try {
      const response = await fetch(`/api/v1/workflows/${workflowId}/gather`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ enabled }),
      });
      if (response.ok) setGather((await response.json()) as WorkflowGather);
    } finally {
      setBusy(false);
    }
  };

  if (!gather) return null;
  const state = badge(gather);
  const shown = gather.installOn && gather.enabled && (gather.status === "active" || gather.status === "trial");

  return (
    <section className="workflow-detail-section">
      <div className="flex items-center justify-between gap-3 self-start">
        <h3>Learned data gathering</h3>
        <Badge variant={state.variant}>{state.label}</Badge>
      </div>
      <div className="workflow-detail-section-body grid gap-3">
        <p className="text-text2 leading-[1.5]">{describeGather(gather)}</p>
        {gather.status === "rejected" && gather.enabled && gather.lastError ? (
          <p className="text-xs text-text3">Reason: {gather.lastError}</p>
        ) : null}
        {shown ? (
          <Disclosure title="Read calls" meta={String(gather.calls.length)}>
            <ol className="grid gap-2 px-3.5 pb-3 text-xs">
              {gather.calls.map((call) => (
                <li key={call.id} className="grid gap-1">
                  <span className="font-semibold text-text2">
                    {call.id} · {call.tool}
                  </span>
                  <code className="whitespace-pre-wrap break-words text-text3">{JSON.stringify(call.input)}</code>
                </li>
              ))}
            </ol>
          </Disclosure>
        ) : null}
        {gather.assumptions.length > 0 ? (
          <div className="grid gap-1.5">
            <p className="text-xs font-semibold text-text2">What this rests on</p>
            <ul className="grid gap-1.5 text-xs text-text2">
              {gather.assumptions.map((item) => (
                <li key={item.text} className="flex items-start justify-between gap-3">
                  <span className="leading-[1.5]">{item.text}</span>
                  <Badge variant={item.review === "confirmed" ? "live" : item.review === "rejected" ? "danger" : "muted"}>
                    {REVIEW_LABEL[item.review]}
                  </Badge>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
        {gather.installOn ? (
          <Checkbox
            label="Learn this workflow's data gathering"
            checked={gather.enabled}
            disabled={busy}
            onCheckedChange={(checked) => void toggle(checked === true)}
            className="text-xs text-text3"
          />
        ) : null}
      </div>
    </section>
  );
}
