import { expect } from "vitest";
import { body, type Case } from "../src/case";

const id = (r: { body: unknown }, key: string) => String((body(r as never)[key] as { id: string }).id);

export const adminCases: Case[] = [
  {
    op: "GET /admin/services", name: "reports each external service", status: 200, request: { query: { refresh: "1" } },
    check: (r) => {
      const services = body(r).services as { id: string; state: string }[];
      expect(services.map((s) => s.id)).toEqual(["inference", "embedding", "sandbox", "file-store", "computer", "agent-confinement"]);
    },
  },
  { op: "GET /admin/services", name: "is for administrators only", as: "member", status: 403 },
  {
    op: "GET /admin/overview", name: "reports the counts for the index pages", status: 200,
    check: (r) => {
      expect(typeof body(r).setupComplete).toBe("boolean");
    },
  },
  { op: "GET /admin/overview", name: "is for administrators only", as: "member", status: 403 },
  {
    op: "GET /admin/graphjin/config", name: "reports the config descriptions and the stored config", status: 200,
    check: (r) => {
      expect(Array.isArray(body(r).descriptions)).toBe(true);
    },
  },
  { op: "GET /admin/graphjin/config", name: "is for administrators only", as: "member", status: 403 },
  { op: "GET /admin/graphjin/sources", name: "is for administrators only", as: "member", status: 403 },
  {
    op: "POST /admin/graphjin/sources", name: "is for administrators only", as: "member", status: 403,
    request: { body: { action: "remove_source", name: "none" } },
  },
  { op: "GET /admin/graphjin/tables", name: "is for administrators only", as: "member", status: 403, request: { query: { source: "none" } } },
  { op: "GET /admin/graphjin/operations", name: "is for administrators only", as: "member", status: 403, request: { query: { source: "none" } } },
  { op: "GET /admin/graphjin/history", name: "is for administrators only", as: "member", status: 403 },
  { op: "GET /admin/graphjin/history/{id}", name: "is for administrators only", as: "member", status: 403, request: { params: { id: "1" } } },
  {
    op: "POST /admin/graphjin/history/{id}/restore", name: "is for administrators only", as: "member", status: 403,
    request: { params: { id: "1" }, body: {} },
  },
  { op: "GET /admin/change-password", name: "reports the password state", status: 200 },
  {
    op: "POST /admin/change-password", name: "refuses an install that connects by URL", status: 409,
    request: { body: { password: "contract-password-0123" } },
  },
  {
    op: "GET /admin/channels/settings", name: "lists the three channels", status: 200,
    check: (r) => {
      expect((body(r).channels as { id: string }[]).map((c) => c.id)).toEqual(["slack", "telegram", "hud"]);
    },
  },
  {
    op: "POST /admin/channels/settings", name: "needs at least one value", status: 400,
    request: { body: { channel: "slack", values: {} } },
  },
  {
    op: "POST /admin/channels/settings", name: "refuses an unknown channel", status: 400,
    request: { body: { channel: "fax", state: "on" } },
  },
  {
    op: "GET /admin/channels/replies", name: "reports where Slack and Telegram answers go", status: 200,
    check: (r) => {
      expect(Object.keys(body(r)).sort()).toEqual(["keptFromUpgrade", "slack", "telegram"]);
    },
  },
  {
    op: "PUT /admin/channels/replies", name: "refuses a place that is not a chat ID", status: 400,
    request: { body: { channel: "slack", mode: "listed", places: ["#general"] } },
  },
  { op: "GET /admin/data-access", name: "lists the rules", status: 200 },
  { op: "GET /admin/data-access/settings", name: "reports the setting", status: 200 },
  {
    op: "PATCH /admin/data-access/settings", name: "needs the worker", status: 503,
    request: { body: { enabled: false } },
  },
  { op: "PATCH /admin/data-access/settings", name: "needs a boolean", status: 400, request: { body: {} } },
  { op: "GET /admin/data-access/tables", name: "needs a source", status: 400 },
  {
    op: "POST /admin/data-access", name: "needs every field", status: 400,
    request: { body: { groupId: "x" } },
  },
  { op: "DELETE /admin/data-access/{ruleId}", name: "refuses an unknown rule", status: 404, request: (c) => ({ params: { ruleId: c.ids.unknownId } }) },
  {
    op: "GET /admin/devices", name: "lists both seeded devices", status: 200,
    check: (r, c) => {
      const devices = body(r).devices as { id: string; userId: string; name: string }[];
      expect(devices.map((d) => d.userId).sort()).toEqual(["contract-admin", "contract-member"]);
      c.ids.memberDeviceId = devices.find((d) => d.userId === "contract-member")!.id;
    },
  },
  { op: "DELETE /admin/devices/{deviceId}", name: "refuses an unknown device", status: 404, request: (c) => ({ params: { deviceId: c.ids.unknownId } }) },
  {
    op: "GET /admin/directory", name: "reports no provider without Scalekit sign-in", status: 200,
    check: (r) => expect(body(r).provider).toBeNull(),
  },
  {
    op: "POST /admin/directory", name: "refuses a sync without a provider", status: 404,
    request: { body: {} },
    check: (r) => expect(body(r)).toEqual({ error: "no directory provider is configured", code: "no_provider" }),
  },
  {
    op: "GET /admin/groups", name: "lists the built-in groups", status: 200,
    check: (r) => expect((body(r).groups as { slug: string }[]).map((g) => g.slug)).toEqual(expect.arrayContaining(["administrators", "everyone"])),
  },
  {
    op: "POST /admin/groups", name: "creates a group", status: 201,
    request: { body: { name: "Contract buyers", description: "Made by the contract tests" } },
    check: (r, c) => {
      c.ids.groupId = id(r, "group");
    },
  },
  { op: "POST /admin/groups", name: "refuses a group with no name", status: 400, request: { body: {} } },
  { op: "GET /admin/groups/{groupId}", name: "reads the new group", status: 200, request: (c) => ({ params: { groupId: c.ids.groupId } }) },
  { op: "GET /admin/groups/{groupId}", name: "refuses an unknown group", status: 404, request: (c) => ({ params: { groupId: c.ids.unknownId } }) },
  {
    op: "PATCH /admin/groups/{groupId}", name: "renames the group", status: 200,
    request: (c) => ({ params: { groupId: c.ids.groupId }, body: { name: "Contract planners" } }),
    check: (r) => expect(body(r).group).toMatchObject({ name: "Contract planners" }),
  },
  {
    op: "POST /admin/groups/{groupId}/members", name: "adds the member", status: 200,
    request: (c) => ({ params: { groupId: c.ids.groupId }, body: { userId: c.ids.memberUserId } }),
  },
  {
    op: "GET /admin/users/{userId}/access", name: "shows the member's new group", status: 200,
    request: (c) => ({ params: { userId: c.ids.memberUserId } }),
    check: (r) => expect(body(r).administrator).toBe(false),
  },
  { op: "GET /admin/items", name: "lists the item types", status: 200 },
  {
    op: "POST /admin/item-grants", name: "grants the member's workflow to the group", status: 200,
    request: (c) => ({ body: { groupId: c.ids.groupId, itemType: "workflow", itemId: c.ids.memberWorkflowId } }),
  },
  {
    op: "GET /admin/item-grants", name: "lists the holders of the workflow", status: 200,
    request: (c) => ({ query: { itemType: "workflow", itemId: c.ids.memberWorkflowId } }),
  },
  { op: "GET /admin/item-grants", name: "needs an item", status: 400 },
  {
    op: "DELETE /admin/item-grants", name: "removes the grant", status: 200,
    request: (c) => ({ body: { groupId: c.ids.groupId, itemType: "workflow", itemId: c.ids.memberWorkflowId } }),
  },
  { op: "POST /admin/item-grants", name: "needs a group and an item", status: 400, request: { body: {} } },
  {
    op: "DELETE /admin/groups/{groupId}/members", name: "removes the member", status: 200,
    request: (c) => ({ params: { groupId: c.ids.groupId }, body: { userId: c.ids.memberUserId } }),
  },
  { op: "GET /admin/idp-rules", name: "lists the rules", status: 200 },
  { op: "POST /admin/idp-rules", name: "needs both groups", status: 400, request: { body: {} } },
  {
    op: "POST /admin/idp-rules", name: "refuses an unknown directory group", status: 404,
    request: (c) => ({ body: { ssoGroupId: c.ids.unknownId, userGroupId: c.ids.groupId } }),
  },
  { op: "DELETE /admin/idp-rules/{ruleId}", name: "removes nothing for an unknown rule", status: 200, request: (c) => ({ params: { ruleId: c.ids.unknownId } }) },
  { op: "DELETE /admin/groups/{groupId}", name: "deletes the group", status: 200, request: (c) => ({ params: { groupId: c.ids.groupId } }) },
  { op: "DELETE /admin/groups/{groupId}", name: "refuses a deleted group", status: 404, request: (c) => ({ params: { groupId: c.ids.groupId } }) },
  {
    op: "GET /admin/packs", name: "lists the pack catalog", status: 200,
    check: (r) => {
      expect(Array.isArray(body(r).packs)).toBe(true);
    },
  },
  { op: "GET /admin/packs", name: "is for administrators only", as: "member", status: 403 },
  {
    op: "GET /admin/packs/{packId}/{action}", name: "reports a pack that is not installed", status: 404,
    request: { params: { packId: "slack", action: "status" } },
    check: (r) => {
      expect(body(r).error).toBe("pack slack is not installed");
    },
  },
  {
    op: "GET /admin/packs/{packId}/{action}", name: "plans a pack that is not installed", status: 200,
    request: { params: { packId: "slack", action: "plan" } },
    check: (r) => {
      const plan = body(r) as { packId: string; entries: Array<{ action: string }> };
      expect(plan.packId).toBe("slack");
      expect(plan.entries.length).toBeGreaterThan(0);
      expect(plan.entries.every((entry) => entry.action === "create")).toBe(true);
    },
  },
  {
    op: "GET /admin/packs/{packId}/{action}", name: "checks a pack that is not installed", status: 200,
    request: { params: { packId: "slack", action: "doctor" } },
    check: (r) => {
      expect(body(r)).toEqual({ packId: "slack", status: "blocked", checks: [{ id: "installation", status: "blocked", detail: "pack is not installed" }] });
    },
  },
  {
    op: "GET /admin/packs/{packId}/{action}", name: "fails on a pack that is not in the catalog", status: 400,
    request: { params: { packId: "no-such-pack", action: "inspect" } },
  },
  {
    op: "POST /admin/packs/{packId}/{action}", name: "refuses a review with an unknown input", status: 400,
    request: { params: { packId: "slack", action: "review" }, body: { inputs: { nope: 1 } } },
    check: (r) => {
      expect(body(r).error).toBe("unknown pack input nope");
      expect((body(r).diagnostic as { phase: string }).phase).toBe("review");
    },
  },
  {
    op: "POST /admin/packs/{packId}/{action}", name: "refuses to review a change to a pack that is not installed", status: 400,
    request: { params: { packId: "slack", action: "review" }, body: { operation: "configure" } },
    check: (r) => expect(body(r).error).toBe("pack must be installed before reviewing this operation"),
  },
  {
    op: "POST /admin/packs/{packId}/{action}", name: "refuses to uninstall a pack that is not installed", status: 400,
    request: { params: { packId: "slack", action: "uninstall" }, body: {} },
    check: (r) => {
      expect(body(r).error).toBe("pack slack is not installed");
      expect((body(r).diagnostic as { phase: string }).phase).toBe("uninstall");
    },
  },
  {
    op: "POST /admin/packs/{packId}/{action}", name: "refuses to configure a pack that is not installed", status: 400,
    request: { params: { packId: "slack", action: "configure" }, body: {} },
    check: (r) => {
      expect(body(r).error).toBe("pack slack must be installed before it can be configured");
      expect((body(r).diagnostic as { phase: string }).phase).toBe("configure");
    },
  },
  {
    op: "POST /admin/packs/{packId}/{action}", name: "refuses to upgrade a Magento pack that is not installed", status: 400,
    request: { params: { packId: "magento", action: "upgrade" }, body: {} },
    check: (r) => {
      expect(body(r).error).toBe("pack magento must be installed before it can be upgraded");
      expect((body(r).diagnostic as { phase: string }).phase).toBe("upgrade");
    },
  },
  {
    op: "POST /admin/packs/upload", name: "refuses an archive that is not a ZIP", status: 400,
    request: { raw: { body: "not a zip", type: "application/zip" } },
  },
  {
    op: "GET /admin/packs/{packId}/controls", name: "lists the pack controls", status: 200,
    request: { params: { packId: "magento" } },
    check: (r) => expect(body(r)).toMatchObject({ pack: { id: "magento", name: "Magento" }, controls: [], rules: [], changesets: [], handoffs: [], activity: [], operations: [] }),
  },
  { op: "POST /admin/packs/{packId}/controls", name: "refuses an unknown action", status: 400, request: { params: { packId: "magento" }, body: {} } },
  {
    op: "POST /admin/packs/{packId}/controls", name: "refuses a domain that the pack does not declare", status: 400,
    request: { params: { packId: "slack" }, body: { action: "update_domain", domain: "catalog", enabled: true } },
    check: (r) => expect(body(r).error).toBe("unknown Slack change domain"),
  },
  { op: "POST /admin/packs/upload", name: "needs a ZIP archive", status: 415, request: { raw: { body: "not a zip", type: "text/plain" } } },
  { op: "GET /admin/packs/{packId}/{action}", name: "refuses an unknown operation", status: 404, request: { params: { packId: "magento", action: "nothing" } } },
  { op: "POST /admin/packs/{packId}/{action}", name: "refuses an unknown operation", status: 404, request: { params: { packId: "magento", action: "nothing" }, body: {} } },
  { op: "GET /admin/public-url", name: "reports the address", status: 200 },
  {
    op: "PUT /admin/public-url", name: "saves an address", status: 200,
    request: { body: { url: "https://openneko.contract.test" } },
    check: (r) => expect(body(r).saved).toBe("https://openneko.contract.test"),
  },
  { op: "PUT /admin/public-url", name: "clears the address", status: 200, request: { body: { url: "" } } },
  { op: "PUT /admin/public-url", name: "refuses an address that is not a URL", status: 400, request: { body: { url: "not a url" } } },
  { op: "GET /admin/reckon-webhooks", name: "lists the webhooks", status: 200 },
  {
    op: "POST /admin/reckon-webhooks", name: "adds a webhook for a workflow", status: 201,
    request: (c) => ({ body: { reckonWorkflowId: "contract-hook", workflowId: c.ids.adminWorkflowId, token: "contract-hook-token-0123456789" } }),
  },
  { op: "POST /admin/reckon-webhooks", name: "needs every field", status: 400, request: { body: {} } },
  { op: "DELETE /admin/reckon-webhooks/{reckonWorkflowId}", name: "removes the webhook", status: 200, request: { params: { reckonWorkflowId: "contract-hook" } } },
  { op: "DELETE /admin/reckon-webhooks/{reckonWorkflowId}", name: "refuses a removed webhook", status: 404, request: { params: { reckonWorkflowId: "contract-hook" } } },
  { op: "GET /admin/signin/status", name: "reports the provider and the users", status: 200 },
  { op: "POST /admin/signin/provider", name: "refuses an unknown provider", status: 400, request: { body: { provider: "nothing" } } },
  { op: "POST /admin/signin/email-provider", name: "refuses an unknown provider", status: 400, request: { body: { provider: "nothing", from: "a@b.test" } } },
  { op: "POST /admin/signin/test", name: "needs an email address", status: 400, request: { body: { email: "nope" } } },
  { op: "POST /admin/signin/domains", name: "refuses a value that is no email domain", status: 400, request: { body: { domains: ["not a domain"] } } },
  { op: "GET /admin/models", name: "lists the models and routes", status: 200 },
  {
    op: "POST /admin/models", name: "adds a model and shows its key only as a mask", status: 201,
    request: {
      body: {
        name: "contract-cheap", provider: "openai-compatible", model: "qwen3",
        config: { url: "https://models.contract.test/v1" }, secrets: { apiKey: "sk-contract-0193" },
        price: { inputUsdPer1M: 0.5, outputUsdPer1M: 2 },
      },
    },
    check: (r, c) => {
      c.ids.modelId = id(r, "model");
      expect(JSON.stringify(r.body)).not.toContain("sk-contract-0193");
    },
  },
  {
    op: "POST /admin/models", name: "refuses a name in use", status: 409,
    request: { body: { name: "contract-cheap", provider: "openai-compatible", model: "q", config: { url: "https://models.contract.test/v1" } } },
  },
  { op: "POST /admin/models", name: "refuses a provider not in the list", status: 400, request: { body: { name: "x", provider: "no-such" } } },
  { op: "PUT /admin/models/{modelId}", name: "changes the model", status: 200, request: (c) => ({ params: { modelId: c.ids.modelId }, body: { model: "qwen3-large" } }) },
  { op: "PUT /admin/models/{modelId}", name: "refuses an unknown model", status: 404, request: (c) => ({ params: { modelId: c.ids.unknownId }, body: {} }) },
  { op: "PUT /admin/model-routes", name: "routes agent turns to the model", status: 200, request: (c) => ({ body: { task: "turn", modelId: c.ids.modelId } }) },
  { op: "PUT /admin/model-routes", name: "keeps the default route on the default model", status: 400, request: (c) => ({ body: { task: "default", modelId: c.ids.modelId } }) },
  { op: "PUT /admin/model-routes", name: "refuses an unknown model", status: 404, request: (c) => ({ body: { task: "bot_names", modelId: c.ids.unknownId } }) },
  { op: "DELETE /admin/models/{modelId}", name: "refuses a model a route uses", status: 409, request: (c) => ({ params: { modelId: c.ids.modelId } }) },
  { op: "PUT /admin/model-routes", name: "clears the turn route", status: 200, request: { body: { task: "turn" } } },
  { op: "DELETE /admin/models/{modelId}", name: "removes the model", status: 200, request: (c) => ({ params: { modelId: c.ids.modelId } }) },
  { op: "DELETE /admin/models/{modelId}", name: "refuses an unknown model", status: 404, request: (c) => ({ params: { modelId: c.ids.unknownId } }) },
  { op: "GET /admin/release-notice", name: "reports the running version", status: 200, check: (r) => expect(typeof body(r).current).toBe("string") },
  { op: "GET /admin/release-notice", name: "is for administrators only", as: "member", status: 403 },
  { op: "POST /admin/release-notice/dismiss", name: "refuses a body with no version", status: 400, request: { body: {} } },
  { op: "POST /admin/release-notice/dismiss", name: "is for administrators only", as: "member", status: 403, request: { body: { version: "1.0.0" } } },
  { op: "POST /admin/diagnosis", name: "makes a report", status: 200, check: (r) => expect(String(body(r).fileName)).toMatch(/^openneko-diagnosis-/) },
  { op: "POST /admin/diagnosis", name: "is for administrators only", as: "member", status: 403 },
  { op: "GET /admin/spend", name: "reports the limits", status: 200 },
  {
    op: "PUT /admin/spend", name: "saves the limits", status: 200,
    request: { body: { runCapUsd: 5, orgHourlyUsd: 200, orgDailyUsd: 500, workflowHourlyUsd: 50, workflowDailyUsd: 200, warnPercent: 80 } },
  },
  { op: "PUT /admin/spend", name: "refuses a negative cap", status: 400, request: { body: { runCapUsd: -1 } } },
  { op: "DELETE /admin/spend/alerts/{alertId}", name: "refuses an unknown alert", status: 404, request: (c) => ({ params: { alertId: c.ids.unknownId } }) },
  {
    op: "PUT /admin/spend/workflows/{workflowId}", name: "sets a workflow ceiling", status: 200,
    request: (c) => ({ params: { workflowId: c.ids.adminWorkflowId }, body: { hourlyUsd: 10, dailyUsd: 40 } }),
  },
  {
    op: "DELETE /admin/spend/workflows/{workflowId}", name: "removes the workflow ceiling", status: 200,
    request: (c) => ({ params: { workflowId: c.ids.adminWorkflowId } }),
  },
  {
    op: "PUT /admin/workflow-api-limits", name: "saves the limits", status: 200,
    request: { body: { rollingTokenBudget: 1_000_000, rollingCostMicrosBudget: 50_000_000 } },
  },
  { op: "PUT /admin/workflow-api-limits", name: "refuses a budget out of range", status: 400, request: { body: { rollingTokenBudget: 1, rollingCostMicrosBudget: 1 } } },
  { op: "GET /admin/workflow-api-limits", name: "reports the limits", status: 200 },
  {
    op: "GET /admin/users", name: "lists the users", status: 200,
    check: (r) => {
      const users = body(r).users as { id: string; role: string }[];
      expect(users.map((u) => u.id)).toEqual(expect.arrayContaining(["contract-admin", "contract-member"]));
    },
  },
  { op: "GET /admin/users", name: "is for administrators only", as: "member", status: 403 },
  {
    op: "POST /admin/users", name: "adds a member", status: 201,
    request: { body: { email: "new.member@contract.test", name: "New Member", role: "member" } },
    check: (r, c) => {
      c.ids.newUserId = id(r, "user");
    },
  },
  { op: "POST /admin/users", name: "needs an email address", status: 400, request: { body: { email: "nope", role: "member" } } },
  {
    op: "PATCH /admin/users/{userId}", name: "turns the new member off", status: 200,
    request: (c) => ({ params: { userId: c.ids.newUserId }, body: { disabled: true } }),
  },
  { op: "PATCH /admin/users/{userId}", name: "needs a change", status: 400, request: (c) => ({ params: { userId: c.ids.newUserId }, body: {} }) },
  { op: "GET /onboarding/status", name: "reports the onboarding state", status: 200 },
  { op: "GET /onboarding/wizard", name: "reads the onboarding wizard state", status: 200 },
  { op: "POST /onboarding/submit", name: "needs a company name", status: 400, request: { body: {} } },
  { op: "GET /policies", name: "lists the policies", status: 200 },
  { op: "GET /policies/{policyId}", name: "refuses an unknown policy", status: 404, request: (c) => ({ params: { policyId: c.ids.unknownId } }) },
  { op: "GET /policies/proposals", name: "lists the pending rule proposals", status: 200 },
  { op: "GET /policies/proposals", name: "refuses a member", as: "member", status: 403 },
  {
    op: "POST /policies/proposals/{proposalId}/confirm", name: "refuses an unknown proposal", status: 404,
    request: (c) => ({ params: { proposalId: c.ids.unknownId } }),
  },
  {
    op: "POST /policies/proposals/{proposalId}/reject", name: "refuses an unknown proposal", status: 404,
    request: (c) => ({ params: { proposalId: c.ids.unknownId } }),
  },
  { op: "GET /admin/team-proposals", name: "lists the pending team changes", status: 200 },
  { op: "GET /admin/team-proposals", name: "refuses a member", as: "member", status: 403 },
  {
    op: "POST /admin/team-proposals/{proposalId}/confirm", name: "refuses an unknown change", status: 404,
    request: (c) => ({ params: { proposalId: c.ids.unknownId } }),
  },
  {
    op: "POST /admin/team-proposals/{proposalId}/reject", name: "refuses an unknown change", status: 404,
    request: (c) => ({ params: { proposalId: c.ids.unknownId } }),
  },
  { op: "PATCH /policies/{policyId}", name: "needs a change", status: 400, request: (c) => ({ params: { policyId: c.ids.unknownId }, body: {} }) },
  {
    op: "POST /policies/{policyId}/pack-choice", name: "needs ask or auto", status: 400,
    request: (c) => ({ params: { policyId: c.ids.unknownId }, body: { mode: "never" } }),
  },
  {
    op: "POST /policies/{policyId}/pack-choice", name: "refuses a rule with no waiting choice", status: 404,
    request: (c) => ({ params: { policyId: c.ids.unknownId }, body: { mode: "ask" } }),
  },
  {
    op: "POST /policies/{policyId}/pack-choice", name: "refuses a member", as: "member", status: 403,
    request: (c) => ({ params: { policyId: c.ids.unknownId }, body: { mode: "ask" } }),
  },
];
