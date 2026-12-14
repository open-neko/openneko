import { describe, expect, it } from "vitest";
import {
  createScrubber
} from "../src/work/secret-scrubber";

describe("createScrubber", () => {
  it("redacts a value of length 8 or more", () => {
    const s = createScrubber(["xoxb-abc"]);
    expect(s("token is xoxb-abc and again xoxb-abc")).toBe(
      "token is [REDACTED] and again [REDACTED]",
    );
  });

  it("longest-first ordering: overlapping secrets get the longer one masked first", () => {
    const long = "xoxb-secret-long";
    const short = "xoxb-secret";
    const s = createScrubber([short, long]);
    // The combined string contains the long value once; we want it
    // replaced as a whole, not as short+leftover.
    expect(s(`token=${long}`)).toBe("token=[REDACTED]");
  });

  it("deduplicates input values", () => {
    const s = createScrubber(["xoxb-abc", "xoxb-abc"]);
    expect(s("xoxb-abc")).toBe("[REDACTED]");
  });

  it("escapes regex metachars in values", () => {
    const s = createScrubber(["sk-?.+(weird)$"]);
    expect(s("contains sk-?.+(weird)$ literal")).toBe("contains [REDACTED] literal");
  });

  it("non-string input passes through (defensive)", () => {
    const s = createScrubber(["xoxb-abc"]);
    expect(s(null as unknown as string)).toBe(null);
    expect(s(undefined as unknown as string)).toBe(undefined);
  });
});
