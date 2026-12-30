"use client";

import Link from "next/link";
import { useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { ArrowUp } from "lucide-react";
import type { BotSummary } from "@/lib/bots";
import { coworkerFace, coworkerStatus, greetName, homeFace, type CoworkerStatus } from "@/lib/chat-home";
import { daypartAt, greetingAt, useNow, type Daypart } from "@/lib/daypart";
import { Badge, type BadgeVariant } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty";
import { Input } from "@/components/ui/field";
import { LocalDateTime } from "@/components/ui/local-date-time";
import { SkeletonList } from "@/components/ui/skeleton";
import { sendOnOpen } from "@/lib/voice/spoken-send";
import { useDictation } from "@/lib/voice/useDictation";
import { BotAvatar } from "./BotAvatar";
import { GroupList } from "./GroupList";
import { NewChatMenu } from "./NewChatMenu";
import { VoiceButton } from "./VoiceButton";
import { useChatYou } from "./chat-you";
import { useBots } from "./useBots";
import { useHomeLine } from "./useHomeLine";

const TAG: Record<CoworkerStatus, { text: string; variant: BadgeVariant } | null> = {
  "needs-you": { text: "Needs you", variant: "watch" },
  working: { text: "At work", variant: "muted" },
  news: null,
  problem: { text: "Hit a problem", variant: "danger" },
  quiet: null,
};

function CoworkerNote({ bot, status, daypart }: { bot: BotSummary; status: CoworkerStatus; daypart: Daypart }) {
  if (status === "working") return <>Writing…</>;
  if (status === "problem") return <>The last run did not finish. Open the chat to see why.</>;
  if (status !== "quiet" && bot.preview) return <>{bot.preview}</>;
  if (bot.lastCheckAt) {
    return (
      <>
        {daypart === "night" ? "Asleep. Last check: " : "Last check: "}
        <LocalDateTime value={bot.lastCheckAt} relativeDay />.
      </>
    );
  }
  return <>{bot.preview || "No work yet. Open the chat to give it some."}</>;
}

function Coworker({ bot, daypart }: { bot: BotSummary; daypart: Daypart }) {
  const status = coworkerStatus(bot);
  const face = coworkerFace(bot, daypart);
  const tag = TAG[status];
  return (
    <li>
      <Card
        as={Link}
        href={bot.threadId ? `/chat/t/${bot.threadId}` : "/chat"}
        variant="interactive"
        padding="compact"
        className={`home-coworker is-${status}`}
      >
        <BotAvatar coat={bot.coat} pattern={bot.pattern} size={44} state={face} animated={face !== "idle"} aria-hidden />
        <span className="home-coworker-copy">
          <span className="home-coworker-top">
            <span className={`home-coworker-name${status === "news" ? " is-unread" : ""}`}>{bot.name}</span>
            {tag ? <Badge variant={tag.variant}>{tag.text}</Badge> : null}
          </span>
          <span className="home-coworker-note">
            <CoworkerNote bot={bot} status={status} daypart={daypart} />
          </span>
        </span>
      </Card>
    </li>
  );
}

function HomeComposer({ owner }: { owner: BotSummary }) {
  const router = useRouter();
  const [text, setText] = useState("");
  const inputRef = useRef<HTMLInputElement | null>(null);
  const thread = owner.threadId;
  const dictation = useDictation({ inputRef, text, onChange: setText, onSend: open, boxKey: owner.id });

  function open(how: "pressed" | "turn-ended") {
    const seed = text.trim();
    if (seed && thread && how === "turn-ended") sendOnOpen(thread);
    router.push(seed ? `/chat/t/${thread}?seed=${encodeURIComponent(seed)}` : `/chat/t/${thread}`);
  }

  const status = dictation.hint ?? dictation.notice;
  if (!thread) return null;
  return (
    <form
      className="home-composer"
      onSubmit={(event) => {
        event.preventDefault();
        dictation.send();
      }}
    >
      <Input
        ref={inputRef}
        dir="auto"
        value={text}
        onChange={(event) => {
          dictation.interrupt();
          setText(event.target.value);
        }}
        placeholder={`Message ${owner.name}`}
        aria-label={`Message ${owner.name}`}
        className="home-composer-input"
      />
      <VoiceButton dictation={dictation} size="icon" />
      <Button type="submit" variant="primary" size="icon" aria-label={`Open the chat with ${owner.name}`}>
        <ArrowUp aria-hidden="true" strokeWidth={2.2} />
      </Button>
      {status ? (
        <p role="status" className="home-composer-status">
          {status}
        </p>
      ) : null}
    </form>
  );
}

export default function ChatHome() {
  const { bots, groups, failed } = useBots();
  const you = greetName(useChatYou());
  const now = useNow();
  const daypart = daypartAt(now);
  const line = useHomeLine(bots);

  if (failed) {
    return (
      <main className="chat-home">
        <EmptyState title="Bots did not load" body="Reload the page to try again." />
      </main>
    );
  }
  if (bots === null) {
    return (
      <main className="chat-home">
        <SkeletonList rows={3} variant="row" label="Loading bots" />
      </main>
    );
  }

  const owner = bots.find((bot) => bot.isDefault) ?? null;
  const coworkers = bots.filter((bot) => bot !== owner);
  const face = homeFace(bots, daypart);

  return (
    <main className="chat-home">
      <div className="home-hello">
        <p className="home-when">
          {new Intl.DateTimeFormat(undefined, { weekday: "long", hour: "numeric", minute: "2-digit" }).format(now)}
        </p>
        <h1 className="chat-home-title">
          {greetingAt(now)}
          {you ? `, ${you}` : ""}.
        </h1>
        <p className="home-line" aria-live="polite">
          {line}
        </p>
      </div>

      {owner ? (
        <div className="home-face">
          <BotAvatar coat={owner.coat} pattern={owner.pattern} size={112} state={face} animated={face !== "idle"} aria-hidden />
        </div>
      ) : null}

      <section className="home-coworkers" aria-label="Your coworkers">
        <div className="chat-home-head">
          <h2 className="home-label">{coworkers.length ? "Your coworkers" : "You have no coworkers yet"}</h2>
          <NewChatMenu />
        </div>
        {coworkers.length ? (
          <ul className="home-coworker-list">
            {coworkers.map((bot) => (
              <Coworker key={bot.id} bot={bot} daypart={daypart} />
            ))}
          </ul>
        ) : null}
        <GroupList groups={groups} />
      </section>

      {owner ? <HomeComposer owner={owner} /> : null}
    </main>
  );
}
