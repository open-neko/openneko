import { describe, expect, it } from "vitest";
import { goalPauseLabel } from "@/lib/bots";

describe("goalPauseLabel", () => {
  it("gives no label for a goal that runs", () => {
    expect(goalPauseLabel({ state: "active", pausedReason: "" })).toBeNull();
  });
  it("names the pause that the person made", () => {
    expect(goalPauseLabel({ state: "paused", pausedReason: "person" })).toBe("Paused");
  });
  it("says why the server paused a goal", () => {
    expect(goalPauseLabel({ state: "paused", pausedReason: "no_progress" })).toBe("Paused: 5 checks with no new step");
  });
});
