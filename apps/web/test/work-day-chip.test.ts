import { describe, expect, it } from "vitest";
import { dayLabel, sameLocalDay } from "../src/app/(work)/work/work-day-chip";

describe("day chip", () => {
  const now = new Date(2026, 11, 20, 15, 0);
  it("names today and yesterday", () => {
    expect(dayLabel(new Date(2026, 11, 20, 0, 5).toISOString(), now)).toBe("Today");
    expect(dayLabel(new Date(2026, 11, 19, 23, 55).toISOString(), now)).toBe("Yesterday");
  });
  it("leaves out the year in this year and gives it for an older year", () => {
    expect(dayLabel(new Date(2026, 2, 4, 9).toISOString(), now)).not.toMatch(/2026/);
    expect(dayLabel(new Date(2025, 2, 4, 9).toISOString(), now)).toMatch(/2025/);
  });
  it("compares days in local time", () => {
    expect(sameLocalDay(new Date(2026, 11, 20, 0, 1).toISOString(), new Date(2026, 11, 20, 23, 59).toISOString())).toBe(true);
    expect(sameLocalDay(new Date(2026, 11, 19, 23, 59).toISOString(), new Date(2026, 11, 20, 0, 1).toISOString())).toBe(false);
  });
});
