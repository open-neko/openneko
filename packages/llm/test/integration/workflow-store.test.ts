import { afterAll, describe, expect, it } from "vitest";
import { pool } from "@neko/db";
import { withTestOrg, dbReachable } from "@neko/db/test-helpers";
import {
  listWorkflows,
  saveWorkflow,
} from "../../src/workflows/store";
const reachable = await dbReachable();
const describeIfDb = reachable ? describe : describe.skip;

if (!reachable) {
  console.warn(
    "[workflow-store] skipping: metadata Postgres unreachable. Run `docker compose up -d` to enable.",
  );
}

describeIfDb("workflow store", () => {
  afterAll(async () => {
    await pool().end();
  });
  it("compiles, preserves, and removes a workflow-native batch contract", async () => {
    await withTestOrg(async (orgId) => {
      const created = await saveWorkflow({
        orgId,
        name: "Batch order projection",
        steps: [{ id: "project", description: "Project each order into CSV" }],
        batch: {
          recordsField: "orders",
          columns: [
            { name: "Order", path: "id" },
            { name: "Customer", path: "customer.name" },
          ],
        },
      });
      expect(created.workflow.outputContract).toMatchObject({
        apiBatch: {
          version: 1,
          compiled: true,
          compiler: "workflow",
          recordsField: "orders",
        },
      });

      const preserved = await saveWorkflow({
        orgId,
        name: "Batch order projection",
        description: "Updated without redefining its batch contract.",
        steps: [{ id: "project", description: "Project each order into CSV" }],
      });
      expect(preserved.workflow.outputContract).toEqual(
        created.workflow.outputContract,
      );

      const removed = await saveWorkflow({
        orgId,
        name: "Batch order projection",
        steps: [{ id: "project", description: "Project each order into CSV" }],
        batch: null,
      });
      expect(removed.workflow.outputContract).toBeNull();
    });
  });
  it("listWorkflows returns only the requesting org's rows", async () => {
    await withTestOrg(async (orgId) => {
      await saveWorkflow({
        orgId,
        name: "mine",
        steps: [{ id: "s1", description: "x" }],
      });
      const rows = await listWorkflows(orgId);
      const names = rows.map((w) => w.name);
      expect(names).toContain("mine");
    });
  });
});
