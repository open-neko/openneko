"use client";

import { FormEvent, useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import AppHeader from "@/components/AppHeader";
import PageHeading from "@/components/PageHeading";
import SectionNav from "@/components/SectionNav";
import { ActionGroup } from "@/components/ui/action-group";
import { Button, ButtonLink } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Disclosure } from "@/components/ui/disclosure";
import { Field, Input, NativeSelect, Textarea } from "@/components/ui/field";
import { LocalDateTime } from "@/components/ui/local-date-time";
import { Badge, type BadgeVariant } from "@/components/ui/badge";
import { confirmDialog } from "@/components/ConfirmModal";
import { Card } from "@/components/ui/card";

type CheckText = {
  label?: string;
  ready?: string;
  notReady?: string;
  readyStatus?: string;
  notReadyStatus?: string;
};

export type PageSection =
  | {
      kind: "checks";
      items?: Record<string, CheckText>;
      areaChecks?: { prefix: string; label: string; readyStatus?: string; notReadyStatus?: string };
    }
  | {
      kind: "domainControls";
      eligible: string;
      approvalOnly: string;
      automatic: string;
      approval: string;
      enabledLabel?: string;
      autoLabel: string;
      summary?: string;
      limitsLabel?: string;
      caps?: Array<{ key: string; label: string; domains?: string[] }>;
    }
  | { kind: "notice"; title: string; text: string }
  | {
      kind: "autoRules";
      title: string;
      description?: string;
      areaLabel?: string;
      unavailable: string;
      noArea?: string;
      defaults?: { dailyCap?: number; cooldownSeconds?: number };
    }
  | {
      kind: "activity";
      title: string;
      description?: string;
      empty: string;
      limit?: number;
      execution?: Record<string, string>;
      jobReference?: string;
    }
  | { kind: "handoffs"; title: string; description?: string; empty: string };

export type PackPage = {
  title: string;
  description?: string;
  shortcuts?: {
    title: string;
    description?: string;
    items: Array<{ place: keyof typeof PLACES; title: string; text: string }>;
  };
  cards: Array<{ title: string; description?: string; sections: PageSection[] }>;
};

type PackStatus = {
  packId: string;
  version: string;
  availableVersion?: string;
  status: string;
  readiness: Record<string, { status: string; reason: string | null }>;
  installedAt: string | null;
  lastError: string | null;
};

type DoctorResult = {
  packId: string;
  status: string;
  checks: Array<{ id: string; status: string; detail: string }>;
};

type DomainControl = {
  domain: string;
  automationEligible: boolean;
  enabled: boolean;
  autoExecute: boolean;
  readiness: string;
  readinessReason: string | null;
  readinessMessage: string;
  ruleAction?: string | null;
  caps: Record<string, number>;
};

type ActivityItem = {
  id: string;
  kind: "change" | "handoff";
  title: string;
  description: string;
  outcome: "completed" | "reverted" | "awaiting_approval" | "in_progress" | "needs_attention" | "failed" | "cancelled";
  outcomeLabel: string;
  affectedCount: number;
  source: "requested_change" | "automatic_rule" | "test";
  sourceLabel: string;
  isTest: boolean;
  occurredAt: string;
  currentState: string | null;
  technical: {
    reference: string;
    area: string;
    operation: string;
    execution: string;
    originalRequest: string;
    bulkReference: string | null;
    inverseOfReference: string | null;
  };
};

export type PackControls = {
  pack: { id: string; name: string };
  page: PackPage | null;
  areas: Record<string, string>;
  controls: DomainControl[];
  rules: Array<{
    id: string;
    name: string;
    instruction: string;
    domain: string;
    actionKind: string;
    dailyCap: number;
    cooldownSeconds: number;
    enabled: boolean;
    suspendedReason: string | null;
    isTest: boolean;
  }>;
  activity: ActivityItem[];
};

const PLACES = {
  chat: "/chat",
  workflows: "/workflows",
  actions: "/actions",
  skills: "/skills",
  runs: "/runs",
} as const;

const EXECUTION_LABELS: Record<string, string> = {
  approval_required: "Administrator approval required",
  controlled_automation_eligible: "Automatic under the configured limits",
  handoff_only: "Complete outside OpenNeko",
};

function areaLabel(areas: Record<string, string>, domain: string): string {
  return areas[domain]
    ?? domain.replaceAll("_", " ").replace(/^./, (letter) => letter.toUpperCase());
}

function visibleCaps(
  section: Extract<PageSection, { kind: "domainControls" }>,
  control: DomainControl,
): Array<[string, string, number]> {
  return (section.caps ?? []).flatMap((cap) =>
    (!cap.domains || cap.domains.includes(control.domain)) && typeof control.caps[cap.key] === "number"
      ? [[cap.key, cap.label, control.caps[cap.key]] as [string, string, number]]
      : [],
  );
}

function capSummary(summary: string, control: DomainControl): string {
  return summary.replace(/\{([^{}]+)\}/g, (_, key: string) => String(control.caps[key] ?? 0));
}

async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, { ...init, cache: "no-store" });
  const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
  if (!response.ok) throw new Error(body?.error ?? `Request failed (HTTP ${response.status})`);
  return body as T;
}

function healthLabel(status: string): string {
  if (status === "ready" || status === "installed") return "Healthy";
  if (status === "degraded") return "Needs attention";
  if (status === "removed") return "Not installed";
  return status.replaceAll("_", " ");
}

function checkView(
  section: Extract<PageSection, { kind: "checks" }>,
  areas: Record<string, string>,
  check: DoctorResult["checks"][number],
) {
  const ready = check.status === "ready";
  const area = section.areaChecks && check.id.startsWith(section.areaChecks.prefix)
    ? section.areaChecks
    : null;
  const item = section.items?.[check.id];
  const label = item?.label
    ?? (area ? area.label.replace("{area}", areaLabel(areas, check.id.slice(area.prefix.length))) : null)
    ?? areaLabel(areas, check.id.replaceAll("-", " "));
  const description = (ready ? item?.ready : item?.notReady) ?? check.detail;
  const declaredStatus = ready
    ? item?.readyStatus ?? area?.readyStatus
    : item?.notReadyStatus ?? area?.notReadyStatus;
  return { label, description, statusLabel: declaredStatus ?? checkStatusLabel(check.status) };
}

function checkStatusLabel(status: string): string {
  if (status === "ready") return "Healthy";
  if (status === "optional") return "Optional";
  if (status === "blocked") return "Needs attention";
  return status.replaceAll("_", " ");
}

function checkTone(status: string): BadgeVariant {
  if (status === "ready") return "success";
  if (status === "optional") return "muted";
  return "danger";
}

function dailyLimitLabel(limit: number): string {
  return `Up to ${limit} ${limit === 1 ? "change" : "changes"} per day`;
}

function cooldownLabel(seconds: number): string {
  if (seconds === 0) return "No waiting period";
  if (seconds % 3600 === 0) {
    const hours = seconds / 3600;
    return `At least ${hours} ${hours === 1 ? "hour" : "hours"} between changes`;
  }
  if (seconds % 60 === 0) {
    const minutes = seconds / 60;
    return `At least ${minutes} ${minutes === 1 ? "minute" : "minutes"} between changes`;
  }
  return `At least ${seconds} seconds between changes`;
}

function pausedRuleLabel(reason: string | null): string | null {
  if (!reason) return null;
  if (reason === "suspended_by_admin") return "Paused by an administrator";
  return `Paused: ${reason.replaceAll("_", " ")}`;
}

function activityTone(outcome: ActivityItem["outcome"]): BadgeVariant {
  if (outcome === "completed" || outcome === "reverted") return "success";
  if (outcome === "awaiting_approval" || outcome === "in_progress") return "watch";
  if (outcome === "needs_attention" || outcome === "failed") return "danger";
  return "muted";
}

function automaticDomains(controls: DomainControl[]): DomainControl[] {
  return controls.filter((control) => control.enabled && control.autoExecute && control.automationEligible);
}

export default function PackManagePage({
  packId,
  packName,
  page,
}: {
  packId: string;
  packName: string;
  page: PackPage;
}) {
  const base = `/api/v1/admin/packs/${encodeURIComponent(packId)}`;
  const ruleDefaults = page.cards
    .flatMap((card) => card.sections)
    .find((section) => section.kind === "autoRules")?.defaults;
  const [status, setStatus] = useState<PackStatus | null>(null);
  const [doctor, setDoctor] = useState<DoctorResult | null>(null);
  const [management, setManagement] = useState<PackControls | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<string | null>(null);
  const [rule, setRule] = useState({
    name: "",
    instruction: "",
    domain: "",
    dailyCap: String(ruleDefaults?.dailyCap ?? 5),
    cooldownSeconds: String(ruleDefaults?.cooldownSeconds ?? 3600),
  });

  const refresh = useCallback(async (runDoctor = false) => {
    setLoading(true);
    try {
      const nextStatus = await api<PackStatus>(`${base}/status`).catch((error) => {
        if (error instanceof Error && error.message.includes("not installed")) return null;
        throw error;
      });
      setStatus(nextStatus);
      if (nextStatus && nextStatus.status !== "removed") {
        const [nextManagement, nextDoctor] = await Promise.all([
          api<PackControls>(`${base}/controls`),
          runDoctor ? api<DoctorResult>(`${base}/doctor`) : Promise.resolve(null),
        ]);
        setManagement(nextManagement);
        if (nextDoctor) setDoctor(nextDoctor);
      } else {
        setDoctor(null);
        setManagement(null);
      }
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setLoading(false);
    }
  }, [base]);

  useEffect(() => {
    const initial = window.setTimeout(() => void refresh(true), 0);
    return () => window.clearTimeout(initial);
  }, [refresh]);

  async function runAction(action: "doctor" | "upgrade" | "uninstall") {
    if (
      action === "uninstall" &&
      !(await confirmDialog({
        title: `Remove the ${packName} pack?`,
        description: "OpenNeko keeps the historical metrics and operation records.",
        confirmLabel: "Remove pack",
        destructive: true,
      }))
    )
      return;
    setBusy(action);
    try {
      if (action === "doctor") {
        setDoctor(await api<DoctorResult>(`${base}/doctor`));
        toast.success("Connection and permissions checked.");
      } else {
        await api<PackStatus>(`${base}/${action}`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: "{}",
        });
        toast.success(action === "upgrade" ? `${packName} pack updated.` : `${packName} pack removed safely.`);
        await refresh(action === "upgrade");
      }
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(null);
    }
  }

  async function updateControls(key: string, input: Record<string, unknown>, success: string) {
    setBusy(key);
    try {
      const next = await api<PackControls>(`${base}/controls`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(input),
      });
      setManagement(next);
      toast.success(success);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(null);
    }
  }

  async function createRule(event: FormEvent<HTMLFormElement>, noArea: string) {
    event.preventDefault();
    const eligible = automaticDomains(management?.controls ?? []);
    const control = eligible.find((item) => item.domain === rule.domain) ?? eligible[0];
    if (!control) {
      toast.error(noArea);
      return;
    }
    await updateControls(
      "create-rule",
      {
        action: "create_rule",
        name: rule.name,
        instruction: rule.instruction,
        domain: control.domain,
        actionKind: control.ruleAction ?? "",
        dailyCap: Number(rule.dailyCap),
        cooldownSeconds: Number(rule.cooldownSeconds),
        enabled: true,
      },
      "Automatic rule saved with its daily limit and waiting period.",
    );
    setRule((current) => ({ ...current, name: "", instruction: "" }));
  }

  const installed = status && status.status !== "removed";
  const areas = management?.areas ?? {};
  const label = (domain: string) => areaLabel(areas, domain);

  function renderSection(section: PageSection, index: number) {
    if (section.kind === "checks") {
      if (!doctor) return null;
      return (
        <ul key={index} className="mt-4 flex flex-col gap-3">
          {doctor.checks.map((check) => {
            const view = checkView(section, areas, check);
            return (
              <li key={check.id} className="flex flex-col gap-1 rounded-xl border border-border px-4 py-3 sm:flex-row sm:items-start sm:justify-between">
                <div className="min-w-0 flex-1">
                  <strong className="font-display text-ui-body font-bold text-text">{view.label}</strong>
                  <p className="mt-1 text-ui-body-sm leading-[1.45] text-text3">{view.description}</p>
                  {view.description !== check.detail ? (
                    <Disclosure title="Technical details" className="mt-2">
                      <p className="break-all text-ui-caption leading-[var(--leading-compact)] text-text3">{check.detail}</p>
                    </Disclosure>
                  ) : null}
                </div>
                <Badge variant={checkTone(check.status)} className="mt-1">{view.statusLabel}</Badge>
              </li>
            );
          })}
        </ul>
      );
    }
    if (section.kind === "notice") {
      return (
        <div key={index} className="mt-4 rounded-xl border border-danger/30 bg-danger/5 px-4 py-3">
          <strong className="text-sm text-text">{section.title}</strong>
          <p className="mt-1 text-ui-body-sm leading-[1.5] text-text2">{section.text}</p>
        </div>
      );
    }
    if (!management) return null;
    if (section.kind === "domainControls") {
      return (
        <div key={index} className="mt-4 grid gap-3 sm:grid-cols-2">
          {management.controls.map((control) => (
            <div key={control.domain} className="rounded-xl border border-border px-4 py-4">
              <div className="flex items-start justify-between gap-4">
                <div className="min-w-0 flex-1">
                  <strong className="font-display text-ui-body font-bold text-text">{label(control.domain)}</strong>
                  <p className="mt-1 text-ui-body-sm text-text3">
                    {control.automationEligible ? section.eligible : section.approvalOnly}
                  </p>
                  <p className={`mt-2 font-body text-ui-caption font-semibold ${control.readiness === "ready" && control.enabled ? "text-success-ink" : "text-text3"}`}>
                    {control.readiness !== "ready" || !control.enabled
                      ? control.readinessMessage
                      : control.autoExecute
                        ? section.automatic
                        : section.approval}
                  </p>
                </div>
                <Checkbox
                  label={section.enabledLabel ?? "Enabled"}
                  className="shrink-0 whitespace-nowrap text-ui-caption font-semibold"
                  checked={control.enabled}
                  disabled={busy !== null}
                  onCheckedChange={(checked) => void updateControls(
                    `domain-${control.domain}`,
                    { action: "update_domain", domain: control.domain, enabled: checked === true },
                    `${label(control.domain)} change access updated.`,
                  )}
                />
              </div>
              <Checkbox
                label={section.autoLabel}
                className="mt-4"
                checked={control.autoExecute}
                disabled={busy !== null || !control.enabled || !control.automationEligible}
                onCheckedChange={(checked) => void updateControls(
                  `auto-${control.domain}`,
                  { action: "update_domain", domain: control.domain, autoExecute: checked === true },
                  `${label(control.domain)} automatic execution updated.`,
                )}
              />
              {section.summary ? (
                <p className="mt-2 text-ui-caption leading-[var(--leading-compact)] text-text3">{capSummary(section.summary, control)}</p>
              ) : null}
              {visibleCaps(section, control).length > 0 ? (
                <Disclosure title={section.limitsLabel ?? "Edit limits"} className="mt-3">
                  <div className="grid gap-3 sm:grid-cols-2">
                    {visibleCaps(section, control).map(([key, capLabel, value]) => (
                      <Field key={`${control.domain}-${key}`} label={capLabel} htmlFor={`${control.domain}-${key}`}>
                        <Input
                          id={`${control.domain}-${key}`}
                          key={`${control.domain}-${key}-${value}`}
                          type="number"
                          min="0"
                          defaultValue={value}
                          disabled={busy !== null}
                          onBlur={(event) => {
                            const next = Number(event.target.value);
                            if (Number.isFinite(next) && next >= 0 && next !== value) {
                              void updateControls(
                                `cap-${control.domain}-${key}`,
                                { action: "update_domain", domain: control.domain, caps: { [key]: next } },
                                `${label(control.domain)} limit updated.`,
                              );
                            }
                          }}
                        />
                      </Field>
                    ))}
                  </div>
                </Disclosure>
              ) : null}
            </div>
          ))}
        </div>
      );
    }
    if (section.kind === "autoRules") {
      const eligible = automaticDomains(management.controls);
      const visibleRules = management.rules.filter((item) => !item.isTest);
      const noArea = section.noArea ?? section.unavailable;
      return (
        <div key={index} className="mt-6 border-t border-border pt-5">
          <h3>{section.title}</h3>
          {section.description ? <p className="mt-1 text-ui-body-sm text-text3">{section.description}</p> : null}
          {eligible.length > 0 ? (
            <form className="mt-4 grid gap-3 sm:grid-cols-2" onSubmit={(event) => void createRule(event, noArea)}>
              <Field label="Rule name" htmlFor="pack-rule-name">
                <Input id="pack-rule-name" required maxLength={120} value={rule.name} onChange={(event) => setRule((current) => ({ ...current, name: event.target.value }))} />
              </Field>
              <Field label={section.areaLabel ?? "Area"} htmlFor="pack-rule-domain">
                <NativeSelect id="pack-rule-domain" value={eligible.some((control) => control.domain === rule.domain) ? rule.domain : eligible[0].domain} onChange={(event) => setRule((current) => ({ ...current, domain: event.target.value }))}>
                  {eligible.map((control) => <option key={control.domain} value={control.domain}>{label(control.domain)}</option>)}
                </NativeSelect>
              </Field>
              <Field label="Plain-language instruction" htmlFor="pack-rule-instruction" className="sm:col-span-2">
                <Textarea id="pack-rule-instruction" required maxLength={1000} rows={3} value={rule.instruction} onChange={(event) => setRule((current) => ({ ...current, instruction: event.target.value }))} />
              </Field>
              <Field label="Daily limit" htmlFor="pack-rule-daily-limit">
                <Input id="pack-rule-daily-limit" required type="number" min="1" value={rule.dailyCap} onChange={(event) => setRule((current) => ({ ...current, dailyCap: event.target.value }))} />
              </Field>
              <Field label="Time between changes (seconds)" htmlFor="pack-rule-cooldown">
                <Input id="pack-rule-cooldown" required type="number" min="0" value={rule.cooldownSeconds} onChange={(event) => setRule((current) => ({ ...current, cooldownSeconds: event.target.value }))} />
              </Field>
              <div className="sm:col-span-2"><Button type="submit" disabled={busy !== null}>{busy === "create-rule" ? "Saving…" : "Save automatic rule"}</Button></div>
            </form>
          ) : (
            <p className="mt-3 rounded-lg bg-bg2 px-3 py-3 text-ui-body-sm text-text3">{section.unavailable}</p>
          )}
          {visibleRules.length > 0 ? (
            <ul className="mt-4 flex flex-col gap-2">
              {visibleRules.map((item) => {
                const pausedLabel = pausedRuleLabel(item.suspendedReason);
                return (
                  <li key={item.id} className="flex items-start justify-between gap-3 rounded-xl border border-border px-4 py-3">
                    <div>
                      <strong className="font-display text-ui-body font-bold text-text">{item.name}</strong>
                      <p className="mt-1 text-ui-body-sm text-text3">{item.instruction}</p>
                      <p className="mt-1 text-ui-caption text-text3">{label(item.domain)} · {dailyLimitLabel(item.dailyCap)} · {cooldownLabel(item.cooldownSeconds)}{pausedLabel ? ` · ${pausedLabel}` : ""}</p>
                    </div>
                    <Button
                      type="button"
                      variant="secondary"
                      disabled={busy !== null}
                      onClick={() => void updateControls(
                        `rule-${item.id}`,
                        { action: "set_rule_status", ruleId: item.id, enabled: !item.enabled },
                        item.enabled ? "Automatic rule suspended." : "Automatic rule enabled.",
                      )}
                    >{item.enabled ? "Suspend" : "Enable"}</Button>
                  </li>
                );
              })}
            </ul>
          ) : null}
        </div>
      );
    }
    const handoffsOnly = section.kind === "handoffs";
    const items = management.activity.filter((item) => !handoffsOnly || item.kind === "handoff");
    const everyday = items.filter((item) => !item.isTest);
    const tests = items.filter((item) => item.isTest);
    const execution = { ...EXECUTION_LABELS, ...(section.kind === "activity" ? section.execution : {}) };
    const jobReference = (section.kind === "activity" ? section.jobReference : undefined) ?? "Job reference";
    const limit = section.kind === "activity" ? section.limit ?? 8 : 8;
    return (
      <div key={index} className="mt-6 border-t border-border pt-5">
        <h3>{section.title}</h3>
        {section.description ? <p className="mt-1 text-ui-body-sm text-text3">{section.description}</p> : null}
        {everyday.length === 0 ? (
          <p className="mt-3 text-ui-body-sm text-text3">{section.empty}</p>
        ) : (
          <ActivityList items={everyday.slice(0, limit)} execution={execution} jobReference={jobReference} />
        )}
        {tests.length > 0 ? (
          <Disclosure title="Test activity" meta={`${tests.length} hidden`} className="mt-3">
            <p className="mb-3 text-ui-body-sm text-text3">Local acceptance checks are kept for audit and hidden from everyday activity.</p>
            <ActivityList items={tests} execution={execution} jobReference={jobReference} />
          </Disclosure>
        ) : null}
      </div>
    );
  }

  return (
    <div className="root">
      <AppHeader back={{ href: "/admin/settings", label: "Settings" }}>
        <SectionNav current="admin" />
      </AppHeader>
      <PageHeading title={page.title} description={page.description} />

      {loading && !status ? (
        <Card as="section" className="settings-card"><p className="settings-card-copy">Checking {packName}…</p></Card>
      ) : installed ? (
        <>
        <PackGroup
          kicker="Installed"
          title="Installed packs"
          description="The packs running in this workspace right now."
        >
          <Card as="section" className="settings-card">
            <div className="settings-card-head">
              <div>
                <h2 className="settings-card-title">{packName} pack</h2>
                <p className="settings-card-copy">Version {status.version} · installed {status.installedAt ? <LocalDateTime value={status.installedAt} fallback="recently" /> : "recently"}</p>
                {status.availableVersion ? (
                  <p className="settings-card-copy">Version {status.availableVersion} is ready. You run {status.version}.</p>
                ) : null}
              </div>
              <div className="settings-source">
                <Badge variant={doctor?.status === "blocked" ? "watch" : "success"}>{healthLabel(doctor?.status ?? status.status)}</Badge>
                {status.availableVersion ? <Badge variant="success">Update ready</Badge> : null}
              </div>
            </div>
            {status.lastError ? <p className="mt-3 text-sm text-danger">{status.lastError}</p> : null}
            <ActionGroup align="start" className="mt-5">
              <Button type="button" disabled={busy !== null} onClick={() => void runAction("doctor")}>{busy === "doctor" ? "Checking…" : "Check health"}</Button>
              <Button type="button" variant={status.availableVersion ? "primary" : "secondary"} disabled={busy !== null} onClick={() => void runAction("upgrade")}>{busy === "upgrade" ? "Updating…" : status.availableVersion ? `Update to ${status.availableVersion}` : "Update pack"}</Button>
              <ButtonLink href={`/admin/settings/packs?pack=${encodeURIComponent(packId)}`}>Configure pack</ButtonLink>
            </ActionGroup>
          </Card>

          {page.shortcuts ? (
            <Card as="section" className="settings-card">
              <div className="settings-card-head">
                <div>
                  <h2 className="settings-card-title">{page.shortcuts.title}</h2>
                  {page.shortcuts.description ? <p className="settings-card-copy">{page.shortcuts.description}</p> : null}
                </div>
              </div>
              <div className="mt-4 grid gap-3 sm:grid-cols-2">
                {page.shortcuts.items.filter((item) => item.place in PLACES).map((item) => (
                  <Link key={item.place} href={PLACES[item.place]} className="rounded-xl border border-border px-4 py-3 transition hover:border-accent">
                    <strong className="font-display text-ui-body font-bold text-text">{item.title}</strong>
                    <p className="mt-1 text-ui-body-sm leading-[1.45] text-text3">{item.text}</p>
                  </Link>
                ))}
              </div>
            </Card>
          ) : null}
        </PackGroup>

        <PackGroup
          kicker="Configure"
          title="Settings for installed packs"
          description="Change access, automations, health, and credentials for what's installed."
        >
          {page.cards.map((card, index) => {
            const needsDoctor = card.sections.some((section) => section.kind === "checks");
            const needsControls = card.sections.some((section) => section.kind !== "checks" && section.kind !== "notice");
            if ((needsDoctor && !doctor) || (needsControls && !management)) return null;
            return (
              <Card key={index} as="section" className="settings-card">
                <div className="settings-card-head">
                  <div>
                    <h2 className="settings-card-title">{card.title}</h2>
                    {card.description ? <p className="settings-card-copy">{card.description}</p> : null}
                  </div>
                </div>
                {card.sections.map(renderSection)}
              </Card>
            );
          })}

          <Card as="section" className="settings-card">
            <div className="settings-card-head">
              <div>
                <h2 className="settings-card-title">Remove pack</h2>
                <p className="settings-card-copy">Disables its live configuration and automations. Historical metrics and audit records stay available.</p>
              </div>
              <Button type="button" variant="danger" disabled={busy !== null} onClick={() => void runAction("uninstall")}>{busy === "uninstall" ? "Removing…" : "Remove"}</Button>
            </div>
          </Card>
        </PackGroup>
        </>
      ) : null}
    </div>
  );
}

function PackGroup({
  kicker,
  title,
  description,
  children,
}: {
  kicker: string;
  title: string;
  description?: string;
  children: React.ReactNode;
}) {
  return (
    <section className="settings-group">
      <div className="settings-group-head">
        <span className="settings-group-kicker">{kicker}</span>
        <h2 className="settings-group-title">{title}</h2>
        {description ? <p className="settings-group-copy">{description}</p> : null}
      </div>
      {children}
    </section>
  );
}

function ActivityList({
  items,
  execution,
  jobReference,
}: {
  items: ActivityItem[];
  execution: Record<string, string>;
  jobReference: string;
}) {
  return (
    <ul className="mt-3 flex flex-col gap-2">
      {items.map((item) => (
        <li key={item.id} className="rounded-inner border border-border px-4 py-3">
          <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
            <div className="min-w-0">
              <strong className="font-display text-ui-body font-bold text-text">{item.title}</strong>
              <p className="mt-1 text-ui-body-sm leading-[var(--leading-body)] text-text2">{item.description}</p>
              <p className="mt-1.5 text-ui-caption leading-[var(--leading-compact)] text-text3">
                <LocalDateTime value={item.occurredAt} /> · {item.sourceLabel}
                {item.currentState ? ` · ${item.currentState}` : ""}
              </p>
            </div>
            <Badge variant={activityTone(item.outcome)}>{item.outcomeLabel}</Badge>
          </div>
          <Disclosure title="View details" meta={item.technical.area} className="mt-3">
            <dl className="grid gap-x-5 gap-y-3 text-ui-caption sm:grid-cols-2">
              <div>
                <dt className="font-bold text-text2">Requested as</dt>
                <dd className="mt-0.5 text-text3">{item.technical.originalRequest}</dd>
              </div>
              <div>
                <dt className="font-bold text-text2">How it runs</dt>
                <dd className="mt-0.5 text-text3">{execution[item.technical.execution] ?? item.technical.execution.replaceAll("_", " ")}</dd>
              </div>
              <div>
                <dt className="font-bold text-text2">Operation</dt>
                <dd className="mt-0.5 font-mono text-text3">{item.technical.operation.replaceAll("_", " ")}</dd>
              </div>
              <div>
                <dt className="font-bold text-text2">Audit reference</dt>
                <dd className="mt-0.5 break-all font-mono text-text3">{item.technical.reference}</dd>
              </div>
              {item.technical.inverseOfReference ? (
                <div>
                  <dt className="font-bold text-text2">Restores change</dt>
                  <dd className="mt-0.5 break-all font-mono text-text3">{item.technical.inverseOfReference}</dd>
                </div>
              ) : null}
              {item.technical.bulkReference ? (
                <div>
                  <dt className="font-bold text-text2">{jobReference}</dt>
                  <dd className="mt-0.5 break-all font-mono text-text3">{item.technical.bulkReference}</dd>
                </div>
              ) : null}
            </dl>
          </Disclosure>
        </li>
      ))}
    </ul>
  );
}
