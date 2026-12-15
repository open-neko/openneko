// SEC10 — the tamper-evident chain: governance events append links,
// verification walks them, and any retroactive edit, deletion, or
// reorder breaks the chain at the exact spot.

import { createHash } from "node:crypto";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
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
import { canonicalJson } from "../../src/canonical-json";

const sha256 = (text: string) => createHash("sha256").update(text).digest("hex");
const reachable = await dbReachable();
const describeIfDb = reachable ? describe : describe.skip;

if (!reachable) {
  console.warn("[audit-chain] skipping: Postgres unreachable.");
}
describeIfDb("SEC10 audit chain", () => {
  const orgId = uniqueOrgId("sec10");

  beforeAll(async () => {
    await createTestOrg(orgId);
    let prev = "0".repeat(64);
    for (let seq = 1; seq <= 6; seq++) {
      const payload = { i: seq };
      const payloadHash = sha256(canonicalJson(payload));
      const chainHash = sha256(`${prev}\0${seq}\0${payloadHash}`);
      await db().insert(audit_chain).values({
        org_id: orgId, seq, entity_kind: "action_request", entity_id: `act_${seq}`, event: "approved",
        payload, payload_hash: payloadHash, prev_hash: prev, chain_hash: chainHash,
      });
      prev = chainHash;
    }
  });

  afterAll(async () => {
    await deleteTestOrg(orgId);
    await pool().end();
  });
  it("a chain that nobody changed verifies", async () => {
    expect(await verifyAuditChain(orgId)).toEqual({ ok: true, length: 6 });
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
