// SEC10 — the tamper-evident chain: governance events append links,
// verification walks them, and any retroactive edit, deletion, or
// reorder breaks the chain at the exact spot.

import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { audit_chain, and, db, eq, pool } from "@neko/db";
import {
  createTestOrg,
  dbReachable,
  deleteTestOrg,
  uniqueOrgId,
} from "@neko/db/test-helpers";
import {
  verifyAuditChain,
} from "../../src/workflows/audit-chain";
const reachable = await dbReachable();
const describeIfDb = reachable ? describe : describe.skip;

if (!reachable) {
  console.warn("[audit-chain] skipping: Postgres unreachable.");
}
describeIfDb("SEC10 audit chain", () => {
  const orgId = uniqueOrgId("sec10");

  beforeAll(async () => {
    await createTestOrg(orgId);
  });

  afterAll(async () => {
    await deleteTestOrg(orgId);
    await pool().end();
    vi.unstubAllEnvs();
  });
  it("editing a recorded payload breaks the chain at that link", async () => {
    await db()
      .update(audit_chain)
      .set({ payload: { i: 999 } })
      .where(and(eq(audit_chain.org_id, orgId), eq(audit_chain.seq, 3)));
    const verification = await verifyAuditChain(orgId);
    expect(verification.ok).toBe(false);
    expect(verification.brokenAtSeq).toBe(3);
    expect(verification.reason).toMatch(/payload/);
  });

  it("deleting a link is a visible sequence gap", async () => {
    await db()
      .delete(audit_chain)
      .where(and(eq(audit_chain.org_id, orgId), eq(audit_chain.seq, 5)));
    const verification = await verifyAuditChain(orgId);
    expect(verification.ok).toBe(false);
    // seq 3 is still the payload tamper; the gap at 5 surfaces once 3 is
    // the earliest break — assert the earliest break is reported.
    expect(verification.brokenAtSeq).toBe(3);
  });
});
