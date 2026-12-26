import { describe, expect, it } from "vitest";
import { botStatusLine } from "../src/lib/bot-status";

const now = new Date("2026-12-17T08:00:00Z");
const line = (running: boolean, nextAts: (string | null)[]) =>
  botStatusLine({ running, nextAts, now, locale: "en-GB", timeZone: "UTC" });

describe("botStatusLine", () => {
  it("says Writing while a run is live", () => {
    expect(line(true, ["2026-12-17T09:00:00Z"])).toBe("Writing");
  });
  it("names the next check today, tomorrow or on a later day", () => {
    expect(line(false, ["2026-12-18T09:00:00Z", "2026-12-17T09:00:00Z", null])).toBe("Next routine at 9:00");
    expect(line(false, ["2026-12-18T09:00:00Z"])).toBe("Next routine tomorrow at 9:00");
    expect(line(false, ["2026-12-21T09:00:00Z"])).toBe("Next routine on Mon 21 Dec at 9:00");
  });
  it("uses the locale of the person", () => {
    expect(botStatusLine({ running: false, nextAts: ["2026-12-17T09:00:00Z"], now, locale: "en-US", timeZone: "UTC" })).toBe(
      "Next routine at 9:00 AM",
    );
  });
  it("says Free with no check ahead", () => {
    expect(line(false, [])).toBe("Free");
    expect(line(false, ["2026-12-17T07:00:00Z", null])).toBe("Free");
  });
});
