import { readFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { choiceLabel, fieldLabel, permissionLines, readableWords } from "@/lib/pack-permissions";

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

  it("names each setting with the label of the pack", () => {
    expect(fieldLabel({ key: "magento.max_projected_exposure", label: "Most money one change may move" })).toBe("Most money one change may move");
    expect(fieldLabel({ key: "magento.sku_cooldown_seconds" })).toBe("Magento sku cooldown seconds");
    expect(choiceLabel({ valueLabels: { mariadb: "MariaDB" } }, "mariadb")).toBe("MariaDB");
    expect(choiceLabel({}, "external_network")).toBe("External network");
  });

  it("keeps raw field names in the details part only", async () => {
    const source = await readFile(resolve(here, "../src/components/admin/PackSetup.tsx"), "utf8");
    expect(source).toContain("permissionLines(review.result.permissions)");
    expect(source).toContain("fields: review.result.permissionFields");
    expect(source).not.toContain('"API changes"');
    expect(source).toContain("{choiceLabel(input, value)}");
    expect(source).toContain("label={fieldLabel(input)}");
    expect(source).toContain("label={fieldLabel(secret)}");
    expect(source).not.toMatch(/label\(input\.key\)|label\(secret\.key\)/);
  });
});
