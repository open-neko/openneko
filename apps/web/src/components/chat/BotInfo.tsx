"use client";

import { Pencil, Trash2 } from "lucide-react";
import { useState } from "react";
import { useRouter } from "next/navigation";

import type { NekoPattern } from "@neko/avatars/react";
import type { BotGoal, BotMemory, BotRoutine, BotRoutineRun, BotSchedule } from "@/lib/bots";
import type { BotSummary } from "@/lib/bots";
import { Badge } from "@/components/ui/badge";
import { Button, ButtonLink } from "@/components/ui/button";
import { Disclosure } from "@/components/ui/disclosure";
import { EmptyState } from "@/components/ui/empty";
import { LocalDateTime } from "@/components/ui/local-date-time";
import { FieldInput } from "@/components/ui/field";
import { MenuItem, OverflowMenu } from "@/components/ui/overflow-menu";
import { Row, RowList } from "@/components/ui/row-list";
import { Section } from "@/components/ui/section";
import { Switch } from "@/components/ui/switch";
import { SkeletonList } from "@/components/ui/skeleton";
import { confirmDialog } from "@/components/ConfirmModal";
import { BotAvatar } from "./BotAvatar";
import { BotLookFields, type BotLook } from "./BotLookFields";
import { BotGoals } from "./BotGoals";
import { useBotDetail } from "./useBotDetail";
import { useBots } from "./useBots";

const RUN_STATUS: Record<string, string> = {
  completed: "Finished",
  failed: "Failed",
  cancelled: "Stopped",
  running: "Running",
  queued: "Waiting to run",
};

type Part = "name" | "look";

async function patchBot(botId: string, body: Record<string, unknown>): Promise<BotSummary> {
  const res = await fetch(`/api/v1/bots/${botId}`, {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok || !data.bot) throw new Error(data.error ?? "The change was not saved. Try again.");
  return data.bot as BotSummary;
}

function lookOf(bot: BotSummary): BotLook {
  return { name: bot.name, coat: bot.coat, pattern: bot.pattern as NekoPattern };
}

export default function BotInfo({ botId }: { botId: string }) {
  const { detail, setDetail, failed, busy: routineBusy, setEnabled, changeGoal, removeGoal } = useBotDetail(botId);
  const [look, setLook] = useState<BotLook | null>(null);
  const [saving, setSaving] = useState<Part | null>(null);
  const [notice, setNotice] = useState<{ part: Part; text: string; error?: boolean } | null>(null);
  const [renaming, setRenaming] = useState(false);
  const [name, setName] = useState("");
  const { reload: reloadBots } = useBots();
  const [runsBusy, setRunsBusy] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const router = useRouter();

  const [loadedBot, setLoadedBot] = useState<string | null>(null);
  if (detail && loadedBot !== detail.bot.id) {
    setLoadedBot(detail.bot.id);
    setLook(lookOf(detail.bot));
  }

  if (failed) {
    return (
      <main className="bot-info">
        <EmptyState title="This bot did not load" body="Go back to your chats and try again." />
      </main>
    );
  }
  if (!detail || !look) {
    return (
      <main className="bot-info">
        <SkeletonList rows={3} variant="row" label="Loading the bot" />
      </main>
    );
  }

  const { bot, routines } = detail;
  const rules = detail.rules ?? [];
  const schedules = detail.schedules ?? [];
  const memories = detail.memories ?? [];
  const watches = (detail.watches ?? []).filter((watch) => !routines.some((r) => r.id === watch.workflowId));
  const chatHref = bot.threadId ? `/chat/t/${bot.threadId}` : "/chat";
  const saved = lookOf(bot);
  const lookChanged = look.coat !== saved.coat || look.pattern !== saved.pattern;
  const nameChanged = name.trim() !== "" && name.trim() !== bot.name;

  async function save(part: Part) {
    setSaving(part);
    setNotice(null);
    try {
      const body = part === "name" ? { name: name.trim() } : { coat: look!.coat, pattern: look!.pattern };
      const updated = await patchBot(botId, body);
      setDetail((prev) => (prev ? { ...prev, bot: { ...updated, threadId: prev.bot.threadId, lastMessageAt: prev.bot.lastMessageAt } } : prev));
      setLook(lookOf(updated));
      if (part === "name") setRenaming(false);
      reloadBots();
      setNotice({ part, text: "Saved." });
    } catch (err) {
      setNotice({ part, text: err instanceof Error ? err.message : "The change was not saved.", error: true });
    } finally {
      setSaving(null);
    }
  }

  async function removeBot() {
    const count = routines.length + schedules.length;
    const parts = count
      ? `the bot, its whole chat history and its ${count === 1 ? "routine" : `${count} routines`}`
      : "the bot and its whole chat history";
    const ok = await confirmDialog({
      title: `Delete ${bot.name}?`,
      description: `This deletes ${parts}. You cannot undo this.`,
      confirmLabel: "Delete bot",
      destructive: true,
    });
    if (!ok) return;
    setDeleting(true);
    setDeleteError(null);
    try {
      const res = await fetch(`/api/v1/bots/${botId}`, { method: "DELETE" });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error ?? "The bot was not deleted. Try again.");
      reloadBots();
      router.push("/chat");
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : "The bot was not deleted. Try again.");
      setDeleting(false);
    }
  }

  async function removeSchedule(schedule: BotSchedule) {
    const ok = await confirmDialog({
      title: "Remove this routine?",
      description: `${bot.name} stops this work: ${schedule.instruction}`,
      confirmLabel: "Remove routine",
      destructive: true,
    });
    if (!ok) return;
    const res = await fetch(`/api/v1/bots/${botId}/schedules/${schedule.id}`, { method: "DELETE" });
    if (res.ok) {
      setDetail((prev) => (prev ? { ...prev, schedules: (prev.schedules ?? []).filter((s) => s.id !== schedule.id) } : prev));
    }
  }

  async function dropGoal(goal: BotGoal) {
    const ok = await confirmDialog({
      title: "Remove this goal?",
      description: `${bot.name} stops this work: ${goal.text}`,
      confirmLabel: "Remove goal",
      destructive: true,
    });
    if (ok) await removeGoal(goal.id);
  }

  async function forgetMemory(memory: BotMemory) {
    const ok = await confirmDialog({
      title: "Forget this note?",
      description: `${bot.name} loses this note: ${memory.text}`,
      confirmLabel: "Forget note",
      destructive: true,
    });
    if (!ok) return;
    const res = await fetch(`/api/v1/bots/${botId}/memories/${memory.id}`, { method: "DELETE" });
    if (res.ok) {
      setDetail((prev) => (prev ? { ...prev, memories: (prev.memories ?? []).filter((m) => m.id !== memory.id) } : prev));
    }
  }

  async function loadMoreRuns(routine: BotRoutine) {
    const last = routine.runs[routine.runs.length - 1];
    setRunsBusy(routine.id);
    try {
      const res = await fetch(
        `/api/v1/bots/${botId}/routines/${routine.id}${last ? `?before=${encodeURIComponent(last.id)}` : ""}`,
      );
      if (!res.ok) return;
      const page = (await res.json()) as { runs: BotRoutineRun[]; more: boolean };
      setDetail((prev) =>
        prev
          ? {
              ...prev,
              routines: prev.routines.map((r) =>
                r.id === routine.id ? { ...r, runs: [...r.runs, ...page.runs], moreRuns: page.more } : r,
              ),
            }
          : prev,
      );
    } finally {
      setRunsBusy(null);
    }
  }

  return (
    <main className="bot-info">
      <header className="bot-info-head">
        <div className="bot-info-name">
          <BotAvatar coat={look.coat} pattern={look.pattern} size={56} />
          <h1 className="chat-home-title">{bot.name}</h1>
        </div>
        <div className="bot-info-actions">
          <ButtonLink href={chatHref} variant="secondary">Chat</ButtonLink>
          <OverflowMenu size="icon" label={`More actions for ${bot.name}`}>
            <MenuItem
              onSelect={() => {
                setName(bot.name);
                setNotice(null);
                setRenaming(true);
              }}
            >
              <Pencil aria-hidden="true" strokeWidth={1.9} />
              Change the name or the look
            </MenuItem>
            <MenuItem danger disabled={deleting} onSelect={() => void removeBot()}>
              <Trash2 aria-hidden="true" strokeWidth={1.9} />
              Delete bot
            </MenuItem>
          </OverflowMenu>
        </div>
      </header>
      {deleteError ? <p className="bot-info-copy" role="alert">{deleteError}</p> : null}

      {renaming ? (
        <Section title="Name and look">
          <form
            className="bot-info-rename"
            onSubmit={(event) => {
              event.preventDefault();
              if (nameChanged && saving === null) void save("name");
            }}
          >
            <FieldInput
              label="Bot name"
              value={name}
              maxLength={40}
              onChange={(event) => setName(event.target.value)}
              error={notice?.part === "name" && notice.error ? notice.text : undefined}
            />
            <div className="bot-info-actions">
              <Button type="submit" variant="primary" disabled={!nameChanged || saving !== null}>
                {saving === "name" ? "Saving…" : "Save name"}
              </Button>
            </div>
          </form>
          <form
            className="chat-create-form"
            onSubmit={(event) => {
              event.preventDefault();
              if (lookChanged && saving === null) void save("look");
            }}
          >
            <BotLookFields
              look={look}
              onChange={setLook}
              error={notice?.part === "look" && notice.error ? notice.text : null}
              showName={false}
            />
            <div className="bot-info-actions">
              <Button type="submit" variant="primary" disabled={!lookChanged || saving !== null}>
                {saving === "look" ? "Saving…" : notice?.part === "look" && !notice.error && !lookChanged ? "Saved" : "Save look"}
              </Button>
              <Button type="button" variant="ghost" onClick={() => setRenaming(false)}>
                Close
              </Button>
            </div>
          </form>
        </Section>
      ) : null}

      <Section title="Instructions">
        <p className={bot.instructions.trim() ? "bot-info-text" : "bot-info-copy"}>
          {bot.instructions.trim() || "Nothing yet. Tell the bot in the chat what you want from it."}
        </p>
      </Section>

      <Section title="Goals">
        {(detail.goals ?? []).length === 0 ? (
          <p className="bot-info-copy">No goals yet. Tell me an outcome that you want reached or kept, and I work on it by myself.</p>
        ) : (
          <BotGoals
            goals={detail.goals ?? []}
            busy={routineBusy}
            plain
            onChange={(id, change) => void changeGoal(id, change)}
            onRemove={(goal) => void dropGoal(goal)}
          />
        )}
      </Section>

      <Section title="Routines">
        {routines.length === 0 && watches.length === 0 && schedules.length === 0 ? (
          <p className="bot-info-copy">
            No routines yet. Ask the bot to do something on a schedule, or to watch a workflow.
          </p>
        ) : (
          <RowList>
            {schedules.map((schedule) => (
              <Row
                key={schedule.id}
                title={schedule.instruction}
                meta={schedule.enabled ? schedule.schedule : "Paused"}
                trailing={
                  <>
                    <Switch
                      checked={schedule.enabled}
                      disabled={routineBusy === schedule.id}
                      aria-label={`Run the routine: ${schedule.instruction}`}
                      onCheckedChange={(on) => void setEnabled("schedules", schedule.id, on)}
                    />
                    <OverflowMenu label={`More actions for the routine: ${schedule.instruction}`}>
                      <MenuItem danger onSelect={() => void removeSchedule(schedule)}>
                        <Trash2 aria-hidden="true" strokeWidth={1.9} />
                        Remove routine
                      </MenuItem>
                    </OverflowMenu>
                  </>
                }
              />
            ))}
            {routines.map((routine) => (
              <li key={routine.id}>
                <Disclosure
                  title={
                    <span className="flex min-w-0 flex-col gap-0.5">
                      <span className="font-medium">{routine.name}</span>
                      <span className="text-ui-body-sm font-medium text-text2">{routine.enabled ? routine.schedule : "Paused"}</span>
                    </span>
                  }
                >
                  <div className="bot-routine-body">
                    <div className="bot-routine-top">
                      {routine.description ? <p className="bot-info-copy">{routine.description}</p> : null}
                      <Switch
                        checked={routine.enabled}
                        disabled={routineBusy === routine.id}
                        aria-label={`Run the routine: ${routine.name}`}
                        onCheckedChange={(on) => void setEnabled("routines", routine.id, on)}
                      />
                    </div>
                    <div>
                      <h3 className="bot-routine-label">Recent runs</h3>
                      {routine.runs.length ? (
                        <ul className="bot-routine-runs">
                          {routine.runs.map((run) => (
                            <li key={run.id} className="bot-info-copy">
                              {RUN_STATUS[run.status] ?? "Ran"} · <LocalDateTime value={run.at} relativeDay />
                              {run.summary ? <span className="bot-routine-summary">{run.summary}</span> : null}
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <p className="bot-info-copy">It has not run yet.</p>
                      )}
                      {routine.moreRuns ? (
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={runsBusy === routine.id}
                          onClick={() => void loadMoreRuns(routine)}
                        >
                          {runsBusy === routine.id ? "Loading…" : "Show more runs"}
                        </Button>
                      ) : null}
                    </div>
                    {routine.steps.length ? (
                      <div>
                        <h3 className="bot-routine-label">Steps</h3>
                        <ol className="bot-routine-steps">
                          {routine.steps.map((step, index) => (
                            <li key={index}>{step}</li>
                          ))}
                        </ol>
                      </div>
                    ) : null}
                  </div>
                </Disclosure>
              </li>
            ))}
            {watches.map((watch) => (
              <Row key={watch.workflowId} title={`Watch ${watch.workflow}`} meta="On each new result" />
            ))}
          </RowList>
        )}
      </Section>

      <Section title="Rules">
        {rules.length === 0 ? (
          <p className="bot-info-copy">
            No rules yet. Tell the bot what it may do without asking, and what it must ask you first.
          </p>
        ) : (
          <RowList>
            {rules.map((rule) => (
              <Row
                key={rule.id}
                title={rule.text}
                trailing={
                  <Badge variant={rule.kind === "ask_first" ? "watch" : "success"}>
                    {rule.kind === "go_ahead" ? "Go ahead" : "Ask first"}
                  </Badge>
                }
              />
            ))}
          </RowList>
        )}
      </Section>

      <Section title="Memory">
        {memories.length === 0 ? (
          <p className="bot-info-copy">No notes yet. Tell the bot what it must remember.</p>
        ) : (
          <RowList>
            {memories.map((memory) => (
              <Row
                key={memory.id}
                title={memory.text}
                trailing={
                  <OverflowMenu label={`More actions for the note: ${memory.text}`}>
                    <MenuItem danger onSelect={() => void forgetMemory(memory)}>
                      <Trash2 aria-hidden="true" strokeWidth={1.9} />
                      Forget note
                    </MenuItem>
                  </OverflowMenu>
                }
              />
            ))}
          </RowList>
        )}
      </Section>

      <p className="bot-info-copy">To change anything here, tell the bot in the chat.</p>
    </main>
  );
}
