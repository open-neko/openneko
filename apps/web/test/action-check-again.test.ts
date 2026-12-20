import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, expect, it, vi } from "vitest";

const session = vi.hoisted(() => ({ role: "admin" as "admin" | "member" }));
vi.mock("@/lib/session-client", () => ({
  useSession: () => ({ user: { id: "u", email: "u@example.com", name: null }, role: session.role, authEnabled: true, signedIn: true }),
}));

const { ActionApprovalRow } = await import("../src/app/(work)/work/work-action-approval");

const reason = "The store still holds a special price of AED 0.00 for MARINA-CRN2001. Check the product in the store.";
const tool = {
  id: "t1",
  name: "action_request",
  deltas: [],
  approval: {
    actionRequestId: "ar1",
    actionKind: "shop.manage_catalog",
    intent: "Remove the special price",
    summary: "Remove the special price",
    facts: { headline: "Change a product special price", lines: ["Remove the special price of MARINA-CRN2001."], flags: [], plain: true },
    decision: "pending_approval" as const,
    result: {
      type: "action_request_result" as const,
      action_request_id: "ar1",
      kind: "shop.manage_catalog",
      status: "reconcile_required" as const,
      outcome: { result: { status: "reconcile_required", message: reason } },
    },
  },
};

const render = () => renderToStaticMarkup(createElement(ActionApprovalRow, { threadId: "th", runId: "r", tool }));

beforeEach(() => { session.role = "admin"; });

it("names what the store holds and offers an administrator a check", () => {
  const html = render();
  expect(html).toContain("Needs checking");
  expect(html).toContain("The store still holds a special price of AED 0.00 for MARINA-CRN2001.");
  expect(html).toContain("Check again");
  expect(html).not.toContain("Mark as applied");
});

it("offers no check to a member", () => {
  session.role = "member";
  const html = render();
  expect(html).toContain("The store still holds a special price");
  expect(html).not.toContain("Check again");
});
