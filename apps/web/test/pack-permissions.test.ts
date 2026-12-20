import { readFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { permissionLines, readableWords } from "@/lib/pack-permissions";

const here = dirname(fileURLToPath(import.meta.url));

describe("pack install review", () => {
  it("gives every permission line a title in business words", () => {
    const lines = permissionLines({
      paymentData: "Payment status and amounts only.",
      customerPii: "Only in reports.",
      apiWrite: "Each change waits for approval.",
      network: "api.example.com",
      noMoney: "media gallery entries, stock item",
      bookingNotes: "Reads booking notes.",
    });
    expect(lines.map(line => line.title)).toEqual([
      "Reads customer personal details",
      "Reads payment details",
      "Changes it can ask to make",
      "Connects to addresses outside this computer",
      "Details that carry no money",
      "Booking notes",
    ]);
    for (const line of lines) expect(line.title).not.toMatch(/[_.]|API|Pii|Data\b/);
  });

  it("writes a choice value in readable words", () => {
    expect(readableWords("external_network")).toBe("External network");
    expect(readableWords("hostGateway")).toBe("Host gateway");
  });

  it("keeps raw field names in the details part only", async () => {
    const source = await readFile(resolve(here, "../src/components/admin/PackSetup.tsx"), "utf8");
    expect(source).toContain("permissionLines(review.result.permissions)");
    expect(source).toContain("fields: review.result.permissionFields");
    expect(source).not.toContain('"API changes"');
    expect(source).toContain("{readableWords(String(value))}");
  });
});
