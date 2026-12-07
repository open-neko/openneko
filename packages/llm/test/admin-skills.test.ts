import { describe, expect, it } from "vitest";
import { runSkillScope } from "../src/work/admin-skills";

describe("runSkillScope", () => {
  const installed = ["connect-data", "internal-comms", "xlsx"];

  it("keeps an admin run's entitlements as they are", () => {
    expect(runSkillScope(null, installed, true)).toBeUndefined();
    expect(runSkillScope(["connect-data"], installed, true)).toEqual(["connect-data"]);
  });

  it("gives every other run what it holds, or the installed skills", () => {
    expect(runSkillScope(null, installed, false)).toEqual(installed);
    expect(runSkillScope(["connect-data", "xlsx"], installed, false)).toEqual(["connect-data", "xlsx"]);
    expect(runSkillScope(undefined, [], false)).toEqual([]);
  });
});
