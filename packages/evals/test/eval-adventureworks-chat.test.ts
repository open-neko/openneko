import { describe, expect, it } from "vitest";
import { statesNumber } from "../scripts/eval-adventureworks-chat";

describe("statesNumber", () => {
  it("finds the number in the forms a chat answer uses", () => {
    expect(statesNumber("Southwest billed 9,994,743.67 USD.", 9994743.67, 0.01)).toBe(true);
    expect(statesNumber("Southwest billed **$9.99M**.", 9994743.67, 0.01)).toBe(true);
    expect(statesNumber("It sold 6.1K units.", 6119, 0.001)).toBe(true);
    expect(statesNumber("The rate was 12.5%.", 0.125, 0.01)).toBe(true);
    expect(statesNumber("On 2025-06-29, 40 orders were placed.", 40, 0.01)).toBe(true);
  });

  it("refuses a wrong number, a rough number and a date", () => {
    expect(statesNumber("Southwest billed $9.39M.", 9994743.67, 0.01)).toBe(false);
    expect(statesNumber("About $10M.", 9600000, 0.01)).toBe(false);
    expect(statesNumber("The window ends on 2025-06-29.", 29, 0.01)).toBe(false);
    expect(statesNumber("No number here.", 40, 0.01)).toBe(false);
  });
});
