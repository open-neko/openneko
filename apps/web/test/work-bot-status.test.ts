import { describe, expect, it } from "vitest";
import { botLiveLine } from "@/app/(work)/work/work-bot-status";

describe("botLiveLine", () => {
  it("starts with a plain line before the first status", () => {
    expect(botLiveLine([], null, false)).toBe("Reading your message");
  });
  it("gives a system status in plain words", () => {
    expect(botLiveLine([], "Preparing secure agent workspace…", true)).toBe("Thinking");
    expect(botLiveLine([], "Writing the answer", true)).toBe("Writing");
  });
  it("hides the plan of the bot", () => {
    expect(botLiveLine([], "Answer the question first, as the thumbs_down instructions require.", true)).toBe("Thinking");
  });
});
