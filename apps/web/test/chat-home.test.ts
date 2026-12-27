import { describe, expect, it } from "vitest";
import type { BotSummary } from "@/lib/bots";
import { coworkerFace, coworkerStatus, greetName, homeFace } from "@/lib/chat-home";

const bot = (over: Partial<BotSummary> = {}): BotSummary => ({
  id: "b1",
  name: "Purchasing watcher",
  coat: "ginger",
  pattern: "solid",
  isDefault: false,
  threadId: "t1",
  instructions: "",
  lastMessageAt: null,
  unread: false,
  running: false,
  lastRunFailed: false,
  preview: "",
  needsYou: false,
  lastCheckAt: null,
  ...over,
});

describe("greetName", () => {
  it("uses the first name and skips a placeholder or an email", () => {
    expect(greetName("Amit Deshmukh")).toBe("Amit");
    expect(greetName("You")).toBe("");
    expect(greetName("amit@example.com")).toBe("");
    expect(greetName(null)).toBe("");
  });
});

describe("coworker faces", () => {
  it("puts a quiet coworker to sleep at night only", () => {
    expect(coworkerFace(bot(), "night")).toBe("sleeping");
    expect(coworkerFace(bot(), "day")).toBe("idle");
    expect(coworkerFace(bot({ needsYou: true }), "night")).toBe("listening");
    expect(coworkerFace(bot({ running: true }), "night")).toBe("working");
  });
  it("orders the states of a coworker", () => {
    expect(coworkerStatus(bot({ needsYou: true, running: true }))).toBe("needs-you");
    expect(coworkerStatus(bot({ lastRunFailed: true }))).toBe("problem");
    expect(coworkerStatus(bot())).toBe("quiet");
  });
  it("keeps the home face calm when something waits", () => {
    expect(homeFace([bot()], "dawn")).toBe("happy");
    expect(homeFace([bot({ needsYou: true })], "dawn")).toBe("listening");
    expect(homeFace([bot()], "night")).toBe("idle");
  });
});
