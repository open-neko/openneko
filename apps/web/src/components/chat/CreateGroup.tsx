"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";
import { Button, ButtonLink } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { EmptyState } from "@/components/ui/empty";
import { FieldInput } from "@/components/ui/field";
import { SkeletonList } from "@/components/ui/skeleton";
import { BotAvatar } from "./BotAvatar";
import { useBots } from "./useBots";

const MAX_MEMBERS = 8;

export default function CreateGroup() {
  const router = useRouter();
  const { bots, reload } = useBots();
  const [name, setName] = useState("");
  const [picked, setPicked] = useState<string[]>([]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const ready = name.trim() !== "" && picked.length >= 2 && picked.length <= MAX_MEMBERS;

  async function create() {
    setSaving(true);
    setError(null);
    try {
      const res = await fetch("/api/v1/group-chats", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: name.trim(), botIds: picked }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok || !data.group?.threadId) throw new Error(data.error ?? "The group was not created. Try again.");
      reload();
      router.replace(`/chat/t/${data.group.threadId}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "The group was not created. Try again.");
      setSaving(false);
    }
  }

  if (bots === null) {
    return (
      <main className="chat-create">
        <SkeletonList rows={3} variant="row" label="Loading bots" />
      </main>
    );
  }
  if (bots.length < 2) {
    return (
      <main className="chat-create">
        <h1 className="chat-home-title">New group</h1>
        <EmptyState title="A group needs two bots" body="Make a second bot, then put both in a group." />
        <ButtonLink href="/chat/bots/new" variant="primary">New bot</ButtonLink>
      </main>
    );
  }

  return (
    <main className="chat-create">
      <h1 className="chat-home-title">New group</h1>
      <p className="bot-info-copy">
        A group is one chat with several of your bots. A bot answers when you write @ and its name.
      </p>
      <form
        className="chat-create-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (ready && !saving) void create();
        }}
      >
        <FieldInput
          label="Group name"
          value={name}
          maxLength={60}
          autoFocus
          onChange={(event) => setName(event.target.value)}
          error={error ?? undefined}
        />
        <fieldset className="chat-group-pick">
          <legend className="bot-routine-label">Bots in the group</legend>
          {bots.map((bot) => (
            <Checkbox
              key={bot.id}
              className="chat-group-option"
              checked={picked.includes(bot.id)}
              onCheckedChange={(checked) =>
                setPicked((prev) => (checked === true ? [...prev, bot.id] : prev.filter((id) => id !== bot.id)))
              }
              label={
                <span className="chat-group-option-label">
                  <BotAvatar coat={bot.coat} pattern={bot.pattern} size={28} aria-hidden />
                  {bot.name}
                </span>
              }
            />
          ))}
        </fieldset>
        <Button type="submit" variant="primary" size="lg" disabled={!ready || saving}>
          {saving ? "Creating…" : "Create"}
        </Button>
      </form>
    </main>
  );
}
