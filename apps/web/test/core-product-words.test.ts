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
        "apps/openneko/internal/webfront/a.go": `case kind == "resend.email":`,
        "apps/openneko/internal/webfront/b.go": `PackID: "parallel-search"`,
        "apps/openneko/internal/webfront/c.go": `"google_workspace.gmail": "Send"`,
        "apps/openneko/internal/webfront/d.go": `"slack.message": "Post"`,
        "apps/web/src/app/integrations/e.ts": `packId: "google-workspace"`,
        "apps/web/src/app/integrations/f.ts": "Connect Gmail and Drive",
        "apps/web/src/app/integrations/g.ts": "Google Workspace",
      }),
    ).toHaveLength(11);
  });

  it("keeps the Slack channel and the sign-in email service", () => {
    expect(
      check({
        "apps/openneko/internal/webfront/channelslack.go": "func deliverSlack(",
        "apps/openneko/internal/webfront/adminsignin.go": `"resend": "RESEND_API_KEY",`,
      }),
    ).toEqual([]);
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
