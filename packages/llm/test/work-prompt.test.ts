import { describe, expect, it } from "vitest";
import { buildCardsSection } from "../src/work/prompt";
describe("cards in the final answer", () => {
  it("tells only the Ax responder to write a neko_cards fence", () => {
    expect(buildCardsSection(true, true, true)).toContain("```neko_cards");
    expect(buildCardsSection(true, true)).not.toContain("neko_cards");
  });
});
