import { readFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parse } from "yaml";
import { describe, expect, it } from "vitest";

const here = dirname(fileURLToPath(import.meta.url));
const pageSource = resolve(here, "../src/app/admin/settings/packs/PackManagePage.tsx");
const magentoPage = resolve(here, "../../../packs/magento/page.yaml");

describe("declared pack page", () => {
  it("gives the Magento page approval and automation outcomes instead of numeric risk labels", async () => {
    const declared = await readFile(magentoPage, "utf8");
    const source = await readFile(pageSource, "utf8");

    expect(declared).not.toMatch(/\bclass\s*[012]\b/i);
    expect(source).not.toMatch(/\bclass\s*[012]\b/i);
    expect(declared).toContain("Administrator approval required");
    expect(declared).toContain("Automatic under the configured store limits");
    expect(declared).toContain("Allow routine changes to run automatically");
    expect(declared).toContain("Actions OpenNeko will not perform");
  });

  it("uses shared controls and typography", async () => {
    const source = await readFile(pageSource, "utf8");

    expect(source).toContain('from "@/components/ui/checkbox"');
    expect(source).toContain('from "@/components/ui/field"');
    expect(source).toContain('from "@/components/ui/disclosure"');
    expect(source).toContain('from "@/components/ui/badge"');
    expect(source).toContain("<Checkbox");
    expect(source).toContain("<Field");
    expect(source).toContain("<Input");
    expect(source).toContain("<Disclosure");
    expect(source).toContain("<Badge");
    expect(source).not.toMatch(/<(?:button|input|select|textarea|details|summary)\b/);
    expect(source).not.toMatch(/\bconst\s+(?:FIELD|LABEL|HELP|INPUT)\b/);
    expect(source).toContain("font-display text-ui-body font-bold text-text");
  });

  it("presents change history as plain activity with technical details on demand", async () => {
    const source = await readFile(pageSource, "utf8");
    const declared = await readFile(magentoPage, "utf8");

    expect(declared).toContain("Recent activity");
    expect(source).toContain("item.currentState");
    expect(source).toContain("Test activity");
    expect(source).toContain("rules.filter((item) => !item.isTest)");
    expect(source).toContain("View details");
    for (const text of [source, declared]) {
      expect(text).not.toContain("Recent change-sets and handoffs");
      expect(text).not.toContain("Magento operator skills");
      expect(text).not.toContain('" · inverse"');
    }
  });

  it("draws only the fixed core sections and links only to core places", async () => {
    const source = await readFile(pageSource, "utf8");
    const page = parse(await readFile(magentoPage, "utf8")) as {
      shortcuts: { items: Array<{ place: string }> };
      cards: Array<{ sections: Array<{ kind: string }> }>;
    };

    expect(page.cards.flatMap((card) => card.sections.map((section) => section.kind))).toEqual([
      "domainControls", "notice", "autoRules", "activity", "checks",
    ]);
    expect(page.shortcuts.items.map((item) => item.place)).toEqual(["chat", "workflows", "actions", "skills"]);
    expect(source).not.toMatch(/dangerouslySetInnerHTML|\beval\(|new Function/);
    expect(source).not.toMatch(/magento/i);
  });
});
