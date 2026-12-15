// CV2 — memory fork overlay. Personal layers are copy-on-write over the
// team layer: members shadow (edit) or suppress (hide) team memories
// without touching them, and admins promote personal memories back into
// the team layer with lineage.

import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { app_user, db, eq, pool, work_memory } from "@neko/db";
import {
  createTestOrg,
  dbReachable,
  deleteTestOrg,
  uniqueOrgId,
} from "@neko/db/test-helpers";

vi.mock("../../src/embedding", async () => {
  const EMBEDDING_DIM = 384;
  return {
    EMBEDDING_DIM,
    embedText: vi.fn(async (text: string) => {
      const seed = text
        .split("")
        .reduce((acc, c) => (acc * 31 + c.charCodeAt(0)) >>> 0, 7);
      const v = new Array<number>(EMBEDDING_DIM);
      for (let i = 0; i < EMBEDDING_DIM; i++) {
        v[i] = Math.sin(seed + i) * 0.1;
      }
      return v;
    }),
    vectorLiteral: (vec: number[]) => `[${vec.join(",")}]`,
    embeddingModel: () => "test-model",
  };
});

import {
  rememberWorkMemory
} from "../../src/work/memory";
import { runEmbeddingIndexJob } from "../../src/embedding-jobs";

const reachable = await dbReachable();
const describeIfDb = reachable ? describe : describe.skip;

if (!reachable) {
  console.warn("[memory-fork] skipping: Postgres unreachable.");
}

describeIfDb("CV2 memory fork overlay", () => {
  const orgId = uniqueOrgId("memfork");
  let ada: string;
  let bob: string;

  beforeAll(async () => {
    await createTestOrg(orgId);
    ada = `${orgId}-ada`;
    bob = `${orgId}-bob`;
    await db()
      .insert(app_user)
      .values([
        { id: ada, email: "ada@example.com", org_id: orgId },
        { id: bob, email: "bob@example.com", org_id: orgId },
      ]);
  });

  afterAll(async () => {
    await deleteTestOrg(orgId);
    await pool().end();
    vi.unstubAllEnvs();
  });
  it("existing rows are unchanged for solo orgs (backfill self-link)", async () => {
    // Simulate a pre-CV2 row: origin_id backfilled to id by the migration.
    const memory = await rememberWorkMemory({
      orgId,
      text: "Legacy-shaped row",
      kind: "other",
      scope: "global",
    });
    const [row] = await db()
      .select({ origin: work_memory.origin_id, user: work_memory.user_id })
      .from(work_memory)
      .where(eq(work_memory.id, memory.id));
    expect(row).toEqual({ origin: memory.id, user: null });
  });
});
