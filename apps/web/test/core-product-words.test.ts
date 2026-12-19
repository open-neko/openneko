import { describe, expect, it } from "vitest";
import { findings } from "../../../scripts/check-core-product-words.mjs";

const check = (files: Record<string, string>) => findings(Object.keys(files), (file: string) => files[file] ?? "");

describe("core product word check", () => {
  it("finds a product name in core commands, assets and skills", () => {
    expect(
      check({
        "apps/openneko/cmd/openneko/main.go": "// Magento",
        "apps/openneko/assets/compose/core.yml": "shopify: true",
        "packages/llm/assets/builtin-skills/x/SKILL.md": "such as Magento",
        "apps/openneko/internal/packs/fixtures/x.json": "magento",
      }),
    ).toHaveLength(4);
  });

  it("keeps the old tables of the schema and nothing else", () => {
    const schema = [
      "export const magento_store_control = pgTable(",
      '  "magento_store_control",',
      '    lookup_idx: index("magento_attribute_classification_lookup_idx").on(',
      "  // the Magento pack",
    ].join("\n");
    expect(check({ "packages/db/src/schema.ts": schema })).toEqual([
      "packages/db/src/schema.ts:4: // the Magento pack",
    ]);
  });

  it("skips shipped migrations, the built-in pack index and tests", () => {
    expect(
      check({
        "apps/openneko/assets/migrations/0181_changeset_pack.sql": "magento",
        "apps/openneko/assets/packs/builtin.json": "magento",
        "apps/openneko/internal/packs/testdata/nodepacks.json": "magento",
        "apps/web/src/x.test.ts": "magento",
      }),
    ).toEqual([]);
  });
});
