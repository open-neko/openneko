"use client";

import Link from "next/link";
import type { GroupChat } from "@/lib/bots";
import { LocalDateTime } from "@/components/ui/local-date-time";
import { BotAvatar } from "./BotAvatar";

export function GroupList({
  groups,
  activeThreadId,
  compact = false,
}: {
  groups: GroupChat[];
  activeThreadId?: string | null;
  compact?: boolean;
}) {
  if (groups.length === 0) return null;
  const size = compact ? 22 : 26;
  return (
    <ul className={`chat-list${compact ? " is-compact" : ""}`} aria-label="Groups">
      {groups.map((group) => {
        const active = group.threadId === activeThreadId;
        return (
          <li key={group.threadId}>
            <Link
              href={`/chat/t/${group.threadId}`}
              className={`chat-row${active ? " is-active" : ""}`}
              aria-current={active ? "page" : undefined}
            >
              <span className="chat-group-faces" aria-hidden="true">
                {group.members.slice(0, 2).map((member) => (
                  <BotAvatar key={member.id} coat={member.coat} pattern={member.pattern} size={size} aria-hidden />
                ))}
              </span>
              <span className="chat-row-copy">
                <span className="chat-row-top">
                  <span className="chat-row-title">{group.name}</span>
                  <LocalDateTime value={group.lastMessageAt} className="chat-row-time" relativeDay />
                </span>
                <span className="chat-row-preview">
                  {group.running ? "Working…" : group.preview || group.members.map((m) => m.name).join(", ")}
                </span>
              </span>
            </Link>
          </li>
        );
      })}
    </ul>
  );
}
