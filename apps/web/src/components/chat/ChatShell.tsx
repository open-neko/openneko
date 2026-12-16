"use client";

import Image from "next/image";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { ChevronLeft, Monitor } from "lucide-react";
import type { RailIdentity } from "@/components/AppRail";
import { ButtonLink } from "@/components/ui/button";
import { MenuItem, OverflowMenu } from "@/components/ui/overflow-menu";
import { confirmDialog } from "@/components/ConfirmModal";
import { BotAvatar } from "./BotAvatar";
import { BotMoodProvider, useBotMood } from "./bot-mood";
import { ChatSidebar } from "./ChatSidebar";
import { NekoStyleProvider } from "./neko-style";
import { initials } from "@/lib/initials";
import { BotsProvider, useBots } from "./useBots";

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
    <Link href={`/chat/bots/${current.id}`} className="chat-bot-chip" title={`About ${current.name}`}>
      <BotAvatar
        coat={current.coat}
        pattern={current.pattern}
        size={32}
        state={state}
        aria-hidden
      />
      {current.name}
    </Link>
  );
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
    <ButtonLink href="/chat/computer" variant="ghost" size="icon" aria-label="Your computer" title="Your computer">
      <Monitor aria-hidden="true" strokeWidth={2} />
    </ButtonLink>
  );
}

function YouLink({ identity }: { identity?: RailIdentity }) {
  const label = identity?.user?.name || identity?.user?.email || "You";
  return (
    <Link href="/profile" className="chat-you-chip chat-you-phone" aria-label="You" title="You">
      <span className="chat-you-avatar" aria-hidden="true">{initials(label)}</span>
    </Link>
  );
}

export default function ChatShell({
  identity,
  children,
}: {
  identity?: RailIdentity;
  children: React.ReactNode;
}) {
  const pathname = usePathname() ?? "/chat";
  const inThread = pathname.startsWith("/chat/t");
  const onYou = pathname.startsWith("/profile");
  const inSubpage = inThread || onYou || pathname.startsWith("/chat/bots") || pathname.startsWith("/chat/groups") || pathname.startsWith("/chat/computer");
  const threadId = pathname.match(/^\/chat\/t\/([^/]+)/)?.[1] ?? null;

  return (
    <NekoStyleProvider>
      <BotsProvider>
        <BotMoodProvider>
        <div className="chat-frame">
          <ChatSidebar activeThreadId={threadId} identity={identity} onYou={onYou} />
          <div className="chat-main">
            <header className={`chat-topbar${threadId ? "" : " is-bare"}`}>
              {inSubpage ? (
                <ButtonLink
                  href="/chat"
                  variant="ghost"
                  size="icon"
                  className={inThread ? "chat-back-phone" : undefined}
                  aria-label="Back to chats"
                  title="Back to chats"
                >
                  <ChevronLeft aria-hidden="true" strokeWidth={2} />
                </ButtonLink>
              ) : (
                <Link href="/chat" className="chat-brand chat-brand-phone">
                  <Image src="/cat.png" alt="" width={24} height={25} />
                  <span>OpenNeko</span>
                </Link>
              )}
              {threadId ? <BotChip threadId={threadId} /> : null}
              {threadId ? <ComputerLink /> : null}
              {onYou ? null : <YouLink identity={identity} />}
            </header>
            <div className="chat-shell">{children}</div>
          </div>
        </div>
        </BotMoodProvider>
      </BotsProvider>
    </NekoStyleProvider>
  );
}
