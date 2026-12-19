import { stripWorkMentionBlock } from "@/lib/workflow-mention";
import type { MessageQuote, MessageRecord, ThreadBundle } from "./work-types";

export const REACTIONS = [
  { emoji: "👍", name: "Thumbs up" },
  { emoji: "👎", name: "Thumbs down" },
  { emoji: "❤️", name: "Heart" },
  { emoji: "😂", name: "Laugh" },
  { emoji: "🎉", name: "Party" },
] as const;

const EXCERPT_MAX = 200;

/** The text of a message on one line, cut to max characters. */
export function messageExcerpt(content: string, max = EXCERPT_MAX): string {
  const body = stripWorkMentionBlock(content);
  const unfenced = body.replace(/```[\s\S]*?(```|$)/g, " ");
  const line = (unfenced.trim() ? unfenced : body)
    .replace(/[*#`]/g, "")
    .replace(/[|_]/g, " ")
    .split(/\s+/)
    .filter(Boolean)
    .join(" ");
  const chars = [...line];
  return chars.length > max ? `${chars.slice(0, max).join("").trim()}…` : line;
}

/** A message that the server saved: placeholders and unsent messages have no id yet. */
export function isSavedMessage(message: MessageRecord): boolean {
  return /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(message.id);
}

export function quoteOf(message: MessageRecord, author: string): MessageQuote {
  return { id: message.id, role: message.role === "assistant" ? "assistant" : "user", author, excerpt: messageExcerpt(message.content) };
}

/** The sender line of a message that a pack's outside service posted. */
export function serviceAuthor(message: Pick<MessageRecord, "authorPackLabel">): string {
  const label = message.authorPackLabel?.trim();
  if (!label) return "From a connected service";
  return /\bservice$/i.test(label) ? `From the ${label}` : `From the ${label} service`;
}

/** The reaction after a pick: the same emoji again removes it. */
export function nextReaction(current: string | null | undefined, picked: string): string | null {
  return current === picked ? null : picked;
}

export function withReaction(bundle: ThreadBundle, messageId: string, reaction: string | null): ThreadBundle {
  return {
    ...bundle,
    messages: bundle.messages.map((message) => (message.id === messageId ? { ...message, reaction } : message)),
  };
}

/** The reactions of a fresh page of the thread, on the messages that the reader has. */
export function withReactionsOf(bundle: ThreadBundle, page: Pick<ThreadBundle, "messages">): ThreadBundle {
  const fresh = new Map(page.messages.map((message) => [message.id, message]));
  const botKey = (message: MessageRecord) => JSON.stringify(message.botReactions ?? []);
  let changed = false;
  const messages = bundle.messages.map((message) => {
    const next = fresh.get(message.id);
    if (!next) return message;
    const reaction = next.reaction ?? null;
    if ((message.reaction ?? null) === reaction && botKey(message) === botKey(next)) return message;
    changed = true;
    return { ...message, reaction, botReactions: next.botReactions ?? null };
  });
  return changed ? { ...bundle, messages } : bundle;
}
