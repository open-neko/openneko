"use client";

import Link from "next/link";
import { useCallback, useEffect, useState } from "react";
import { Settings, X } from "lucide-react";
import { Button, ButtonLink } from "@/components/ui/button";
import { SkeletonList } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Tab, Tabs } from "@/components/ui/tabs";
import { onPersonEvent } from "@/lib/person-events";
import { BotAvatar } from "./BotAvatar";
import { BotGoals } from "./BotGoals";
import { BotLibrary } from "./BotLibrary";
import { useBotDetail } from "./useBotDetail";
import type { GroupChat } from "@/lib/bots";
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
    <section className="chat-panel-section" aria-labelledby="chat-panel-computer">
      <h3 id="chat-panel-computer" className="chat-panel-label">Computer</h3>
      <Link href="/chat/computer" className="chat-panel-card chat-panel-computer">
        <span className="chat-panel-copy">
          <span className="chat-panel-name">Your computer</span>
          <span className="chat-panel-meta">{state}</span>
        </span>
        {awake ? (
          <img className="chat-panel-screen" src={`/api/v1/my/computer/screen?frame=${frame}`} alt="" />
        ) : (
          <span className="chat-panel-screen is-asleep" aria-hidden="true" />
        )}
      </Link>
    </section>
  );
}

function Activity({ botId }: { botId: string }) {
  const { detail, failed, busy, setEnabled, changeGoal } = useBotDetail(botId);
  if (failed) return <p className="bot-info-copy" role="alert">The routines did not load. Open the chat again.</p>;
  if (!detail) return <SkeletonList rows={2} variant="row" label="Loading the routines" />;
  const schedules = detail.schedules ?? [];
  const watches = (detail.watches ?? []).filter((watch) => !detail.routines.some((r) => r.id === watch.workflowId));
  const empty = schedules.length === 0 && detail.routines.length === 0 && watches.length === 0;
  const goals = detail.goals ?? [];
  return (
    <>
      <section className="chat-panel-section" aria-labelledby="chat-panel-goals">
        <h3 id="chat-panel-goals" className="chat-panel-label">Goals</h3>
        {goals.length === 0 ? (
          <p className="bot-info-copy">No goals yet. Tell me an outcome that you want reached or kept, and I work on it by myself.</p>
        ) : (
          <BotGoals goals={goals} busy={busy} onChange={(id, change) => void changeGoal(id, change)} />
        )}
      </section>
      <section className="chat-panel-section" aria-labelledby="chat-panel-routines">
        <h3 id="chat-panel-routines" className="chat-panel-label">Routines</h3>
        {empty ? (
          <p className="bot-info-copy">No routines yet. Ask the bot to do something on a schedule, or to watch a workflow.</p>
        ) : (
          <ul className="chat-panel-card chat-panel-rows">
            {schedules.map((schedule) => (
              <li key={schedule.id} className="chat-panel-row">
                <span className="chat-panel-copy">
                  <span className="chat-panel-name">{schedule.instruction}</span>
                  <span className="chat-panel-meta">{schedule.enabled ? schedule.schedule : "Paused"}</span>
                </span>
                <Switch
                  checked={schedule.enabled}
                  disabled={busy === schedule.id}
                  aria-label={`Run the routine: ${schedule.instruction}`}
                  onCheckedChange={(on) => void setEnabled("schedules", schedule.id, on)}
                />
              </li>
            ))}
            {detail.routines.map((routine) => (
              <li key={routine.id} className="chat-panel-row">
                <span className="chat-panel-copy">
                  <span className="chat-panel-name">{routine.name}</span>
                  <span className="chat-panel-meta">{routine.enabled ? routine.schedule : "Paused"}</span>
                </span>
                <Switch
                  checked={routine.enabled}
                  disabled={busy === routine.id}
                  aria-label={`Run the routine: ${routine.name}`}
                  onCheckedChange={(on) => void setEnabled("routines", routine.id, on)}
                />
              </li>
            ))}
            {watches.map((watch) => (
              <li key={watch.workflowId} className="chat-panel-row">
                <span className="chat-panel-copy">
                  <span className="chat-panel-name">Watch {watch.workflow}</span>
                  <span className="chat-panel-meta">On each new result</span>
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>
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
          empty="No files yet. The files that the bot writes, the pictures that it takes of its work and the files that you attach show here."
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
      <section className="chat-panel-section" aria-label="Library">
        <h3 className="chat-panel-label">Library</h3>
        <BotLibrary
          src={`/api/v1/group-chats/${group.threadId}/files`}
          empty="No files yet. The files that you attach in this group and the files that its bots make here show here."
        />
      </section>
    </div>
  );
}
