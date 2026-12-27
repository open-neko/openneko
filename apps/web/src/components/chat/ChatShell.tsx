"use client";

import Image from "next/image";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, useMemo, useState } from "react";
import { ChevronLeft, Monitor, PanelRight, Trash2 } from "lucide-react";
import type { RailIdentity } from "@/components/AppRail";
import { Button, ButtonLink } from "@/components/ui/button";
import { Sheet, SheetContent, SheetDescription, SheetTitle } from "@/components/ui/sheet";
import { MenuItem, OverflowMenu } from "@/components/ui/overflow-menu";
import { confirmDialog } from "@/components/ConfirmModal";
import { BotAvatar } from "./BotAvatar";
import { BotMoodProvider, useBotMood } from "./bot-mood";
import { BotPanel, GroupPanel } from "./BotPanel";
import { ChatSidebar } from "./ChatSidebar";
import { NekoStyleProvider } from "./neko-style";
import { initials } from "@/lib/initials";
import { BotsProvider, useBots } from "./useBots";
import { useBotDetail } from "./useBotDetail";
import { botStatusLine } from "@/lib/bot-status";
import { Tooltip } from "@/components/ui/tooltip";
import { daypartAt, useNow } from "@/lib/daypart";
import { ChatYouProvider } from "./chat-you";

function GroupChip({ threadId }: { threadId: string }) {
  const { groups, reload } = useBots();
  const router = useRouter();
  const group = groups.find((g) => g.threadId === threadId);
  if (!group) return null;
  async function remove() {
    const ok = await confirmDialog({
      title: `Delete ${group!.name}?`,
      description: "This deletes the group and its messages. Your bots stay. You cannot undo this.",
      confirmLabel: "Delete group",
      destructive: true,
    });
    if (!ok) return;
    const res = await fetch(`/api/v1/group-chats/${threadId}`, { method: "DELETE" });
    if (!res.ok) return;
    reload();
    router.push("/chat");
  }
  return (
    <span className="chat-bot-chip">
      <span className="chat-group-faces" aria-hidden="true">
        {group.members.slice(0, 2).map((member) => (
          <BotAvatar key={member.id} coat={member.coat} pattern={member.pattern} size={24} aria-hidden />
        ))}
      </span>
      {group.name}
      <OverflowMenu label={`More actions for ${group.name}`}>
        <MenuItem danger onSelect={() => void remove()}>
          <Trash2 aria-hidden="true" strokeWidth={1.9} />
          Delete group
        </MenuItem>
      </OverflowMenu>
    </span>
  );
}

function BotChip({ threadId }: { threadId: string }) {
  const { bots, groups } = useBots();
  const current = bots?.find((b) => b.threadId === threadId);
  const state = useBotMood(threadId);
  if (!current && groups.some((g) => g.threadId === threadId)) return <GroupChip threadId={threadId} />;
  if (!current) return <span className="chat-bot-chip" />;
  return (
    <Tooltip content={`About ${current.name}`}>
      <Link href={`/chat/bots/${current.id}`} className="chat-bot-chip">
        <BotAvatar
          coat={current.coat}
          pattern={current.pattern}
          size={32}
          state={state}
          aria-hidden
        />
        <span className="chat-bot-chip-text">
          {current.name}
          <BotStatus botId={current.id} running={current.running || (state !== "idle" && state !== "error")} />
        </span>
      </Link>
    </Tooltip>
  );
}

function BotStatus({ botId, running }: { botId: string; running: boolean }) {
  const { detail } = useBotDetail(botId);
  const now = useNow();
  const line = useMemo(() => {
    const nextAts = [
      ...(detail?.routines ?? []).filter((r) => r.enabled && r.nextAt).map((r) => r.nextAt ?? null),
    ];
    return botStatusLine({ running, nextAts, now, asleep: daypartAt(now) === "night" });
  }, [detail, running, now]);
  return <span className="chat-bot-status">{line}</span>;
}

function ComputerLink() {
  const [available, setAvailable] = useState(false);
  useEffect(() => {
    let cancelled = false;
    void fetch("/api/v1/my/computer", { cache: "no-store" })
      .then((res) => (res.ok ? res.json() : null))
      .then((data: { available?: boolean } | null) => {
        if (!cancelled) setAvailable(data?.available === true);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);
  if (!available) return null;
  return (
    <Tooltip content="Your computer">
      <ButtonLink href="/chat/computer" variant="ghost" size="icon" aria-label="Your computer">
        <Monitor aria-hidden="true" strokeWidth={2} />
      </ButtonLink>
    </Tooltip>
  );
}

function YouLink({ identity }: { identity?: RailIdentity }) {
  const label = identity?.user?.name || identity?.user?.email || "You";
  return (
    <Tooltip content="You">
      <Link href="/profile" className="chat-you-chip chat-you-phone" aria-label="You">
        <span className="chat-you-avatar" aria-hidden="true">{initials(label)}</span>
      </Link>
    </Tooltip>
  );
}

const PANEL_WIDE_QUERY = "(min-width: 1281px)";
const PANEL_KEY = "openneko.bot-panel";

/** The panel is a column on a wide screen and a sheet on a narrow one. It starts closed. A person's choice on a wide screen stays. */
function usePanel() {
  const [wide, setWide] = useState(false);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const query = window.matchMedia(PANEL_WIDE_QUERY);
    const read = () => {
      setWide(query.matches);
      setOpen(query.matches && window.localStorage.getItem(PANEL_KEY) === "open");
    };
    read();
    query.addEventListener("change", read);
    return () => query.removeEventListener("change", read);
  }, []);
  function change(next: boolean) {
    setOpen(next);
    if (wide) window.localStorage.setItem(PANEL_KEY, next ? "open" : "closed");
  }
  return { wide, open, change };
}

function ChatFrame({ identity, children }: { identity?: RailIdentity; children: React.ReactNode }) {
  const pathname = usePathname() ?? "/chat";
  const inThread = pathname.startsWith("/chat/t");
  const onYou = pathname.startsWith("/profile");
  const inSubpage = inThread || onYou || pathname.startsWith("/chat/bots") || pathname.startsWith("/chat/groups") || pathname.startsWith("/chat/computer");
  const threadId = pathname.match(/^\/chat\/t\/([^/]+)/)?.[1] ?? null;
  const { bots, groups } = useBots();
  const bot = threadId ? (bots?.find((b) => b.threadId === threadId) ?? null) : null;
  const group = threadId && !bot ? (groups.find((g) => g.threadId === threadId) ?? null) : null;
  const panel = usePanel();
  const hasPanel = Boolean(bot || group);
  const docked = hasPanel && panel.wide && panel.open;
  const title = bot ? `Activity and library of ${bot.name}` : group ? `Library of ${group.name}` : "";
  const daypart = daypartAt(useNow());
  useEffect(() => {
    document.documentElement.dataset.daypart = daypart;
    return () => {
      delete document.documentElement.dataset.daypart;
    };
  }, [daypart]);
  const body = (onClose?: () => void) =>
    bot ? <BotPanel key={bot.id} bot={bot} onClose={onClose} /> : group ? <GroupPanel key={group.threadId} group={group} onClose={onClose} /> : null;

  return (
    <div className={`chat-frame${docked ? " has-panel" : ""}`}>
      <ChatSidebar activeThreadId={threadId} identity={identity} onYou={onYou} />
      <div className="chat-main">
        <header className={`chat-topbar${threadId ? "" : " is-bare"}`}>
          {inSubpage ? (
            <Tooltip content="Back to chats">
              <ButtonLink
                href="/chat"
                variant="ghost"
                size="icon"
                className={inThread ? "chat-back-phone" : undefined}
                aria-label="Back to chats"
              >
                <ChevronLeft aria-hidden="true" strokeWidth={2} />
              </ButtonLink>
            </Tooltip>
          ) : (
            <Link href="/chat" className="chat-brand chat-brand-phone">
              <Image src="/cat.png" alt="" width={24} height={25} />
              <span>OpenNeko</span>
            </Link>
          )}
          {threadId ? <BotChip threadId={threadId} /> : null}
          {threadId && !hasPanel ? <ComputerLink /> : null}
          {hasPanel && !docked ? (
            <Tooltip content={bot ? "Activity and library" : "Library"}>
              <Button
                variant="ghost"
                size="icon"
                aria-label={title}
                aria-expanded={panel.open}
                onClick={() => panel.change(true)}
              >
                <PanelRight aria-hidden="true" strokeWidth={2} />
              </Button>
            </Tooltip>
          ) : null}
          {onYou ? null : <YouLink identity={identity} />}
        </header>
        <div className="chat-shell">{children}</div>
      </div>
      {docked ? (
        <aside className="chat-panel" aria-label={title}>
          {body(() => panel.change(false))}
        </aside>
      ) : null}
      {hasPanel && !panel.wide ? (
        <Sheet open={panel.open} onOpenChange={panel.change}>
          <SheetContent side="right" className="chat-panel-sheet">
            <SheetTitle className="sr-only">{bot?.name ?? group?.name}</SheetTitle>
            <SheetDescription className="sr-only">{bot ? "The routines, the computer and the files of this bot." : "The files of this group."}</SheetDescription>
            {body()}
          </SheetContent>
        </Sheet>
      ) : null}
    </div>
  );
}

export default function ChatShell({
  identity,
  children,
}: {
  identity?: RailIdentity;
  children: React.ReactNode;
}) {
  return (
    <NekoStyleProvider>
      <BotsProvider>
        <BotMoodProvider>
          <ChatYouProvider name={identity?.user?.name ?? ""}>
            <ChatFrame identity={identity}>{children}</ChatFrame>
          </ChatYouProvider>
        </BotMoodProvider>
      </BotsProvider>
    </NekoStyleProvider>
  );
}
