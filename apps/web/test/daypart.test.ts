import { describe, expect, it } from "vitest";
import { daypartAt, greetingAt } from "@/lib/daypart";

const at = (hour: number) => new Date(2026, 11, 28, hour, 30);

describe("daypartAt", () => {
  it("names the part of the day by the local hour", () => {
    expect(daypartAt(at(4))).toBe("night");
    expect(daypartAt(at(5))).toBe("dawn");
    expect(daypartAt(at(8))).toBe("dawn");
    expect(daypartAt(at(9))).toBe("day");
    expect(daypartAt(at(16))).toBe("day");
    expect(daypartAt(at(17))).toBe("dusk");
    expect(daypartAt(at(21))).toBe("night");
    expect(daypartAt(at(23))).toBe("night");
  });
});

describe("greetingAt", () => {
  it("greets by the hour", () => {
    expect(greetingAt(at(8))).toBe("Good morning");
    expect(greetingAt(at(13))).toBe("Good afternoon");
    expect(greetingAt(at(18))).toBe("Good evening");
    expect(greetingAt(at(23))).toBe("Hello");
  });
});
