"use client";

import Image from "next/image";
import Link from "next/link";
import type { RailIdentity } from "@/components/AppRail";
import { SkeletonList } from "@/components/ui/skeleton";
import { initials } from "@/lib/initials";
import { BotList } from "./BotList";
import { GroupList } from "./GroupList";
import { NewChatMenu } from "./NewChatMenu";
import { useBots } from "./useBots";

export const CHAT_DESKTOP_QUERY = "(min-width: 1025px)";

export function ChatSidebar({
  activeThreadId,
  identity,
  onYou = false,
}: {
  activeThreadId: string | null;
  identity?: RailIdentity;
  onYou?: boolean;
}) {
  const { bots, groups } = useBots();
  const name = identity?.user?.name || identity?.user?.email || "You";

  return (
    <aside className="chat-sidebar" aria-label="Chats">
      <div className="chat-sidebar-head">
        <Link href="/chat" className="chat-brand">
          <Image src="/cat.png" alt="" width={24} height={25} />
          <span>OpenNeko</span>
        </Link>
        <NewChatMenu />
      </div>
      {bots === null ? (
        <SkeletonList rows={3} variant="row" label="Loading bots" />
      ) : (
        <div className="chat-lists">
          <BotList bots={bots} activeThreadId={activeThreadId} compact />
          <GroupList groups={groups} activeThreadId={activeThreadId} compact />
        </div>
      )}
      <Link href="/profile" className={`chat-you-row${onYou ? " is-active" : ""}`} aria-current={onYou ? "page" : undefined}>
        <span className="chat-you-avatar" aria-hidden="true">{initials(name)}</span>
        <span className="chat-you-name">{name}</span>
      </Link>
    </aside>
  );
}
