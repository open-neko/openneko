import { describe, expect, it } from "vitest";
import { splitGoal } from "@/lib/bots";

describe("splitGoal", () => {
  it("takes the first sentence as the title", () => {
    expect(splitGoal("Grow revenue month over month. I measure each month. My approach: win back customers.")).toEqual({
      title: "Grow revenue month over month.",
      rest: "I measure each month. My approach: win back customers.",
    });
  });
  it("keeps a number with a decimal point in one sentence", () => {
    expect(splitGoal("Keep the margin over 12.5 percent. I check it each week.").title).toBe("Keep the margin over 12.5 percent.");
  });
  it("gives a goal of one sentence as the title", () => {
    expect(splitGoal(" Keep overdue invoices under 10. ")).toEqual({ title: "Keep overdue invoices under 10.", rest: "" });
  });
});
