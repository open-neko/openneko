import { readFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { PackFailure, failureSentence } from "@/lib/pack-failure";

const here = dirname(fileURLToPath(import.meta.url));

describe("pack apply failure", () => {
  it("writes the reason as one sentence", () => {
    expect(failureSentence(new PackFailure("the data source store already reads tables that this pack needs", { phase: "apply" }))).toBe("The data source store already reads tables that this pack needs.");
    expect(failureSentence("Choose a connection.")).toBe("Choose a connection.");
    expect(failureSentence(new Error(" "))).toBe("OpenNeko gave no reason.");
  });

  it("shows the reason on the page and a table conflict before approval", async () => {
    const source = await readFile(resolve(here, "../src/components/admin/PackSetup.tsx"), "utf8");
    expect(source).toContain("The pack could not be applied. ${failureSentence(error)}");
    expect(source).toContain("The last installation attempt failed. {failureSentence(header.lastError)}");
    expect(source).not.toContain("<Disclosure title=\"Error details\"><p className=\"break-words text-ui-body-sm\">{status.lastError}");
    expect(source).toContain("{review.result.tableConflict}</p>");
    expect(source).toContain("<Disclosure title=\"Error details\"><p className=\"break-words text-ui-body-sm\">{review.result.tableConflictDetail}</p></Disclosure>");
    expect(source).toContain("Boolean(review.result.tableConflict)");
  });
});
