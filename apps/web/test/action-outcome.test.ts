import { describe, expect, it } from "vitest";
import { API_ACTION_KIND, actionOutcome, describeActionFailure, describeOutcome, splitActionError, systemForActionKind } from "@/lib/action-outcome";

describe("actionOutcome", () => {
  it("keeps a person's rejection apart from a system failure", () => {
    expect(actionOutcome("rejected")).toBe("rejected");
    expect(actionOutcome("failed", "failed")).toBe("failed");
  });

  it("reports an executed change that was not confirmed as needing a check", () => {
    expect(actionOutcome("executed", "reconcile_required")).toBe("needs_check");
    expect(actionOutcome("executed", "partially_applied")).toBe("partial");
    expect(actionOutcome("executed", "applied")).toBe("completed");
    expect(actionOutcome("executed", "succeeded")).toBe("completed");
  });
});

describe("describeActionFailure", () => {
  it("names an unreachable system", () => {
    expect(
      describeActionFailure("Every Magento change-set row failed: fetch failed (ECONNREFUSED)", "Magento"),
    ).toBe("OpenNeko could not reach Magento, so it changed nothing. Ask a follow-up to propose it again once Magento is back.");
  });

  it("shows a message that tells an admin what to do", () => {
    const text = "Update the Shop pack to continue. An admin can do this at Admin, Settings, Packs.";
    expect(describeActionFailure(text, "Shop")).toBe(text);
  });

  it("shows the sentence for people and keeps the details back", () => {
    const text =
      "action preflight failed: SKU-1 changed in Magento after the earlier change, so OpenNeko did not prepare an undo.\n\nDetails: entity SKU-1 drifted; inverse draft was not created";
    expect(describeActionFailure(text, "Magento")).toBe(
      "SKU-1 changed in Magento after the earlier change, so OpenNeko did not prepare an undo.",
    );
    expect(splitActionError(text).details).toBe("entity SKU-1 drifted; inverse draft was not created");
  });

  it("falls back to a plain sentence", () => {
    expect(describeActionFailure("boom", "Magento")).toBe("The change did not run in Magento. OpenNeko changed nothing.");
  });
});

describe("describeOutcome", () => {
  it("says nothing extra for a completed change", () => {
    expect(describeOutcome("completed", null, "Magento")).toBeNull();
  });
});

describe("systemForActionKind", () => {
  it("uses the pack name that the server sends", () => {
    expect(systemForActionKind("magento.manage_catalog", "Magento")).toBe("Magento");
    expect(systemForActionKind("magento.manage_catalog")).toBe("the target system");
    expect(systemForActionKind(API_ACTION_KIND, null)).toBe("the company system");
  });
});
