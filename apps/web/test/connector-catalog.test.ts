import { describe, expect, it } from "vitest";
import { connectorsToSetUp, type PackConnector } from "../src/app/integrations/connector-catalog";

const connector = (packId: string, key: string): PackConnector => ({
  packId,
  key,
  label: "Mail",
  description: "Read and send mail.",
  needs: "An admin installs the Mail pack and enters the sign-in details of its Mail app.",
});

describe("connectorsToSetUp", () => {
  it("shows only the connectors that no installed pack offers to the person", () => {
    const available = [connector("mail", "account"), connector("mail", "shared"), connector("files", "account")];
    expect(connectorsToSetUp(available, [{ packId: "mail", key: "account" }])).toEqual([available[1], available[2]]);
    expect(connectorsToSetUp([], [])).toEqual([]);
  });
});
