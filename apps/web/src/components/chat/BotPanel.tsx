"use client";

import Link from "next/link";
import { useCallback, useEffect, useState } from "react";
import { Settings, X } from "lucide-react";
import { Button, ButtonLink } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Row, RowList } from "@/components/ui/row-list";
import { Section } from "@/components/ui/section";
import { SkeletonList } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Tab, Tabs } from "@/components/ui/tabs";
import { onPersonEvent } from "@/lib/person-events";
import { BotAvatar } from "./BotAvatar";
import { BotGoals } from "./BotGoals";
import { BotLibrary } from "./BotLibrary";
import { useBotDetail } from "./useBotDetail";
import { RUN_STATUS, type GroupChat } from "@/lib/bots";
import { LocalDateTime } from "@/components/ui/local-date-time";
import { Tooltip } from "@/components/ui/tooltip";

type Computer = { available: boolean; state: "awake" | "asleep" | "none"; title: string; held: boolean };

function ComputerRow() {
  const [computer, setComputer] = useState<Computer | null>(null);
  const [frame, setFrame] = useState(0);
  const load = useCallback(async () => {
    const res = await fetch("/api/v1/my/computer", { cache: "no-store" }).catch(() => null);
    if (res?.ok) {
      setComputer((await res.json()) as Computer);
      setFrame((n) => n + 1);
    }
  }, []);
  useEffect(() => {
    const first = window.setTimeout(() => void load(), 0);
    const stop = onPersonEvent((event) => {
      if (event.type === "computer" || event.type === "resync") void load();
    });
    return () => {
      window.clearTimeout(first);
      stop();
    };
  }, [load]);

  if (!computer?.available) return null;
  const awake = computer.state === "awake";
  const state = !awake ? "Asleep" : computer.held ? "You hold it" : computer.title ? `Awake · ${computer.title}` : "Awake";
  return (
    <Section variant="label" level={3} title="Computer">
      <Card
        as={Link}
        href="/chat/computer"
        variant="interactive"
        padding="none"
        className="flex min-h-[var(--control-touch)] items-center justify-between gap-3 px-4 py-2.5"
      >
        <span className="flex min-w-0 flex-col gap-0.5">
          <span className="font-medium">Your computer</span>
          <span className="text-ui-body-sm text-text2">{state}</span>
        </span>
        {awake ? (
          <img className="h-[45px] w-[72px] shrink-0 rounded-[var(--radius-sm)] border border-border bg-neutral-soft object-cover" src={`/api/v1/my/computer/screen?frame=${frame}`} alt="" />
        ) : (
          <span className="h-[45px] w-[72px] shrink-0 rounded-[var(--radius-sm)] border border-border bg-neutral-soft" aria-hidden="true" />
        )}
      </Card>
    </Section>
  );
}

function Activity({ botId }: { botId: string }) {
  const { detail, failed, busy, setEnabled, changeGoal } = useBotDetail(botId);
  if (failed) return <p className="bot-info-copy" role="alert">The routines did not load. Open the chat again.</p>;
  if (!detail) return <SkeletonList rows={2} variant="row" label="Loading the routines" />;
  const watches = (detail.watches ?? []).filter((watch) => !detail.routines.some((r) => r.id === watch.workflowId));
  const empty = detail.routines.length === 0 && watches.length === 0;
  const goals = detail.goals ?? [];
  const runs = detail.routines
    .flatMap((routine) => routine.runs.map((run) => ({ ...run, routine: routine.name })))
    .sort((a, b) => b.at.localeCompare(a.at))
    .slice(0, 6);
  return (
    <>
      <Section variant="label" level={3} title="Goals">
        {goals.length === 0 ? (
          <p className="bot-info-copy">No goals yet. Tell me an outcome that you want reached or kept, and I keep it in view in my work.</p>
        ) : (
          <BotGoals goals={goals} busy={busy} onChange={(id, change) => void changeGoal(id, change)} />
        )}
      </Section>
      <Section variant="label" level={3} title="Routines">
        {empty ? (
          <p className="bot-info-copy">No routines yet. Ask me to do work at set times, or to tell you when something changes.</p>
        ) : (
          <RowList framed>
            {detail.routines.map((routine) => (
              <Row
                key={routine.id}
                clampTitle
                title={routine.name}
                meta={routine.enabled ? routine.schedule : "Paused"}
                trailing={
                  <Switch
                    checked={routine.enabled}
                    disabled={busy === routine.id}
                    aria-label={`Run the routine: ${routine.name}`}
                    onCheckedChange={(on) => void setEnabled(routine.id, on)}
                  />
                }
              />
            ))}
            {watches.map((watch) => (
              <Row key={watch.workflowId} clampTitle title={`Follows ${watch.workflow}`} meta="On each new result" />
            ))}
          </RowList>
        )}
      </Section>
      {runs.length > 0 ? (
        <Section variant="label" level={3} title="Recent runs">
          <RowList framed>
            {runs.map((run) => (
              <Row
                key={run.id}
                clampTitle
                title={run.routine}
                meta={
                  <>
                    {RUN_STATUS[run.status] ?? "Ran"} · <LocalDateTime value={run.at} relativeDay />
                    {run.summary ? <span className="line-clamp-2">{run.summary}</span> : null}
                  </>
                }
              />
            ))}
          </RowList>
        </Section>
      ) : null}
      <ComputerRow />
    </>
  );
}

export function BotPanel({
  bot,
  onClose,
}: {
  bot: { id: string; name: string; coat: string; pattern: "solid" | "patch" | "tabby" };
  onClose?: () => void;
}) {
  const [tab, setTab] = useState<"activity" | "library">("activity");
  return (
    <div className="chat-panel-body">
      <div className="chat-panel-head">
        <Tooltip content={`Settings of ${bot.name}`}>
          <ButtonLink
            href={`/chat/bots/${bot.id}`}
            variant="ghost"
            size="icon"
            aria-label={`Settings of ${bot.name}`}
          >
            <Settings aria-hidden="true" strokeWidth={2} />
          </ButtonLink>
        </Tooltip>
        {onClose ? (
          <Tooltip content="Close the panel">
            <Button variant="ghost" size="icon" aria-label="Close the panel" onClick={onClose}>
              <X aria-hidden="true" strokeWidth={2} />
            </Button>
          </Tooltip>
        ) : null}
      </div>
      <div className="chat-panel-who">
        <BotAvatar coat={bot.coat} pattern={bot.pattern} size={56} aria-hidden />
        <h2 className="chat-panel-title">{bot.name}</h2>
        <Tabs aria-label={`About ${bot.name}`}>
          <Tab selected={tab === "activity"} onClick={() => setTab("activity")}>Activity</Tab>
          <Tab selected={tab === "library"} onClick={() => setTab("library")}>Library</Tab>
        </Tabs>
      </div>
      {tab === "activity" ? (
        <Activity botId={bot.id} />
      ) : (
        <BotLibrary
          src={`/api/v1/bots/${bot.id}/files`}
          empty="No files yet. The files that I write, the pictures that I take of my work and the files that you attach show here."
          fromBot="From me"
        />
      )}
    </div>
  );
}

export function GroupPanel({ group, onClose }: { group: GroupChat; onClose?: () => void }) {
  return (
    <div className="chat-panel-body">
      <div className="chat-panel-head is-end">
        {onClose ? (
          <Tooltip content="Close the panel">
            <Button variant="ghost" size="icon" aria-label="Close the panel" onClick={onClose}>
              <X aria-hidden="true" strokeWidth={2} />
            </Button>
          </Tooltip>
        ) : null}
      </div>
      <div className="chat-panel-who">
        <span className="chat-group-faces" aria-hidden="true">
          {group.members.slice(0, 3).map((member) => (
            <BotAvatar key={member.id} coat={member.coat} pattern={member.pattern} size={40} aria-hidden />
          ))}
        </span>
        <h2 className="chat-panel-title">{group.name}</h2>
        <p className="chat-panel-meta">{group.members.map((member) => member.name).join(", ")}</p>
      </div>
      <Section variant="label" level={3} title="Library">
        <BotLibrary
          src={`/api/v1/group-chats/${group.threadId}/files`}
          empty="No files yet. The files that you attach in this group and the files that its bots make here show here."
        />
      </Section>
    </div>
  );
}
