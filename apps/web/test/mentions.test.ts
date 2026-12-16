import { describe, expect, it } from "vitest";

import { linkifyWorkspacePaths } from "../src/lib/linkify-workspace-paths";

describe("mentions in an answer", () => {
  it("marks a name after @", () => {
    expect(linkifyWorkspacePaths("@Purchasing can you get it? (@Neko)")).toBe(
      "[@Purchasing](#mention) can you get it? ([@Neko](#mention))",
    );
  });

  it("leaves an email address and code as they are", () => {
    const text = "Write to ops@example.com or run `npm i @scope/pkg`.";
    expect(linkifyWorkspacePaths(text)).toBe(text);
  });
});
