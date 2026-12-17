import { describe, expect, it } from "vitest";
import { goalChange, goalPauseLabel, splitGoal } from "@/lib/bots";

const note = (value: number | null) => ({ text: "x", moved: true, value, at: "2026-12-17T10:00:00Z" });

describe("goalPauseLabel", () => {
  it("gives no label for a goal that runs", () => {
    expect(goalPauseLabel({ state: "active", pausedReason: "" })).toBeNull();
  });
  it("names the pause that the person made", () => {
    expect(goalPauseLabel({ state: "paused", pausedReason: "person" })).toBe("You paused this goal.");
  });
  it("says why the server paused a goal and what to do", () => {
    expect(goalPauseLabel({ state: "paused", pausedReason: "no_progress" })).toContain("switch this goal on again");
  });
});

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

describe("goalChange", () => {
  it("compares the newest measure with the one before", () => {
    expect(goalChange([note(97), note(null), note(100)])).toBeCloseTo(-3);
  });
  it("gives null with one measure", () => {
    expect(goalChange([note(97)])).toBeNull();
  });
});
