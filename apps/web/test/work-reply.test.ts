import { describe, expect, it } from "vitest";
import {
  isSavedMessage,
  messageExcerpt,
  nextReaction,
  quoteOf,
  serviceAuthor,
  withReaction,
  withReactionsOf,
} from "../src/app/(work)/work/work-reply";
import type { MessageRecord, ThreadBundle } from "../src/app/(work)/work/work-types";

const message = (id: string, role: MessageRecord["role"], content: string): MessageRecord => ({
  id,
  runId: null,
  role,
  content,
  createdAt: "2026-12-17T10:00:00Z",
});

describe("messageExcerpt", () => {
  it("keeps the words on one line", () => {
    expect(messageExcerpt("**Stock** is\n\n# fine")).toBe("Stock is fine");
  });
  it("drops card fences and keeps code when the message is only code", () => {
    expect(messageExcerpt('Here:\n```neko_followups\n{"a":1}\n```\nEnd')).toBe("Here: End");
    expect(messageExcerpt("```\nonly code\n```")).toBe("only code");
  });
  it("drops the mention block of a message", () => {
    expect(messageExcerpt('Run it\n\n::neko-work-mentions::\n[{"kind":"skill","name":"x"}]')).not.toContain("kind");
  });
  it("cuts a long message", () => {
    expect(messageExcerpt("ab ".repeat(10), 8)).toBe("ab ab ab…");
  });
});

describe("reply and reaction helpers", () => {
  it("acts only on a saved message", () => {
    expect(isSavedMessage(message("e0800000-0000-4000-8000-000000000001", "assistant", "x"))).toBe(true);
    expect(isSavedMessage(message("assistant-run-1", "assistant", "x"))).toBe(false);
    expect(isSavedMessage(message("temp-1", "user", "x"))).toBe(false);
  });
  it("quotes a message", () => {
    expect(quoteOf(message("m1", "assistant", "Order **4411** is late."), "Neko")).toEqual({
      id: "m1",
      role: "assistant",
      author: "Neko",
      excerpt: "Order 4411 is late.",
    });
  });
  it("removes the reaction when the same emoji comes again", () => {
    expect(nextReaction(null, "👍")).toBe("👍");
    expect(nextReaction("👍", "👍")).toBeNull();
    expect(nextReaction("👍", "🎉")).toBe("🎉");
  });
  it("sets the reaction of one message", () => {
    const bundle = { messages: [message("a", "assistant", "x"), message("b", "assistant", "y")] } as ThreadBundle;
    const next = withReaction(bundle, "b", "❤️");
    expect(next.messages.map((m) => m.reaction ?? null)).toEqual([null, "❤️"]);
  });
  it("takes the reactions of a fresh page and keeps the rest", () => {
    const bundle = {
      messages: [message("a", "assistant", "x"), { ...message("b", "assistant", "y"), reaction: "👍" }, message("c", "assistant", "z")],
    } as ThreadBundle;
    const page = { messages: [{ ...message("a", "assistant", "x"), reaction: "🎉" }, message("b", "assistant", "y")] };
    const next = withReactionsOf(bundle, page);
    expect(next.messages.map((m) => m.reaction ?? null)).toEqual(["🎉", null, null]);
    expect(withReactionsOf(next, page)).toBe(next);
  });
  it("takes the reactions of bots from a fresh page", () => {
    const bundle = { messages: [message("q", "user", "Thanks")] } as ThreadBundle;
    const chip = { botId: "b1", name: "Neko", emoji: "👍" };
    const page = { messages: [{ ...message("q", "user", "Thanks"), botReactions: [chip] }] };
    const next = withReactionsOf(bundle, page);
    expect(next.messages[0].botReactions).toEqual([chip]);
    expect(withReactionsOf(next, page)).toBe(next);
  });
});

describe("serviceAuthor", () => {
  it("names the pack's service and never a person", () => {
    expect(serviceAuthor({ authorPackLabel: "Magento" })).toBe("From the Magento service");
    expect(serviceAuthor({ authorPackLabel: "Call desk service" })).toBe("From the Call desk service");
    expect(serviceAuthor({ authorPackLabel: "  " })).toBe("From a connected service");
    expect(serviceAuthor({})).toBe("From a connected service");
  });
});
