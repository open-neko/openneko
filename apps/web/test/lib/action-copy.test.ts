import { describe, expect, it } from "vitest";
import { actionApprovalAttribution } from "@/lib/action-copy";

describe("action trust copy", () => {
  it("names the rule or the person who approved the action", () => {
    expect(actionApprovalAttribution('rule "Log customer activity"')).toBe(
      'Run by rule "Log customer activity"',
    );
    expect(actionApprovalAttribution("you")).toBe("Approved by you");
    expect(actionApprovalAttribution("Dana Ortiz")).toBe("Approved by Dana Ortiz");
  });
});
