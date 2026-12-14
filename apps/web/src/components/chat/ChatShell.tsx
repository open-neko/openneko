"use client";

import Image from "next/image";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { ChevronLeft } from "lucide-react";
import type { RailIdentity } from "@/components/AppRail";
import { ButtonLink } from "@/components/ui/button";
import { BotAvatar } from "./BotAvatar";
import { BotMoodProvider, useBotMood } from "./bot-mood";
import { ChatSidebar } from "./ChatSidebar";
import { NekoStyleProvider } from "./neko-style";
import { initials } from "@/lib/initials";
import { BotsProvider, useBots } from "./useBots";

function BotChip({ threadId }: { threadId: string }) {
  const { bots } = useBots();
  const current = bots?.find((b) => b.threadId === threadId);
  const state = useBotMood(threadId);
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
  const inSubpage = inThread || onYou || pathname.startsWith("/chat/bots");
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
