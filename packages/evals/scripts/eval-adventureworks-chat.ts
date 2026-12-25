import { EvalTaskError } from "@neko/evals";
import { app_user, db, pool as metadataPool, setLocalAdministrator } from "@neko/db";
import { ensureOrgWorkspace } from "@neko/llm/work";
import type { EvalEpisode } from "./eval-install";

export type ChatAnswer = {
  status: string;
  error: string | null;
  text: string;
  tools: Record<string, number>;
  ledger: { tokens: number | null; costMicros: number; priced: string }[];
  durationMs: number;
};

// askChat asks one question the way a person does: in a new company chat,
// or in the chat of the person's default bot.
export async function askChat(
  episode: EvalEpisode,
  orgId: string,
  question: string,
  surface: string,
  timeoutMs: number,
  signal?: AbortSignal,
): Promise<ChatAnswer> {
  const started = Date.now();
  const userId = `admin-${orgId}`;
  await ensureOrgWorkspace(orgId);
  await db().insert(app_user).values({ id: userId, email: `${userId}@eval.invalid`, name: "Eval Admin", org_id: orgId });
  await setLocalAdministrator(orgId, userId, true);
  const json = async (path: string, init: RequestInit = {}) => {
    const res = await episode.api(userId, path, init);
    const text = await res.text();
    if (!res.ok) throw new Error(`${path} answered ${res.status}: ${text.slice(0, 300)}`);
    return JSON.parse(text) as Record<string, unknown>;
  };
  let threadId: string;
  if (surface === "bot") {
    const list = (await json("/api/v1/bots")).bots as { isDefault: boolean; threadId: string | null }[];
    threadId = list.find((bot) => bot.isDefault)?.threadId ?? "";
  } else {
    const created = await json("/api/v1/work/threads", { method: "POST", body: "{}" });
    threadId = String((created.thread as { id?: string } | undefined)?.id ?? "");
  }
  if (!threadId) throw new Error(`the ${surface} chat has no thread`);
  const run = await json(`/api/v1/work/threads/${threadId}/runs`, {
    method: "POST",
    body: JSON.stringify({ message: question }),
  });
  const runId = String(run.runId);
  const limit = AbortSignal.any([AbortSignal.timeout(timeoutMs), ...(signal ? [signal] : [])]);
  try {
    await episode.followRun(userId, threadId, runId, () => {}, limit);
  } catch (cause) {
    signal?.throwIfAborted();
    if (!limit.aborted) throw cause;
    throw new EvalTaskError(`the chat run did not end within ${timeoutMs / 1000} s`, "timeout", {
      measurements: { wallDurationMs: Date.now() - started },
    });
  }
  const durationMs = Date.now() - started;
  const { rows: runs } = await metadataPool().query<{ status: string; error: string | null }>(
    `select status, error from work_run where id = $1`,
    [runId],
  );
  const { rows: messages } = await metadataPool().query<{ content: string }>(
    `select content from work_message where run_id = $1 and role = 'assistant' order by created_at`,
    [runId],
  );
  // A bot can hand the question to the company agent, which is a second run
  // of the same company: the tool calls and the spend count both runs.
  const { rows: calls } = await metadataPool().query<{ name: string; n: string }>(
    `select payload->>'name' as name, count(*)::text as n from work_run_event
      where org_id = $1 and kind = 'tool_start' group by 1`,
    [orgId],
  );
  const { rows: ledger } = await metadataPool().query<{ tokens: string | null; cost_micros: string; priced: string }>(
    `select tokens::text as tokens, cost_micros::text as cost_micros, priced from spend_ledger
      where org_id = $1 order by created_at`,
    [orgId],
  );
  return {
    status: runs[0]?.status ?? "missing",
    error: runs[0]?.error ?? null,
    text: messages.map((message) => message.content).join("\n\n"),
    tools: Object.fromEntries(calls.map((call) => [call.name, Number(call.n)])),
    ledger: ledger.map((row) => ({
      tokens: row.tokens === null ? null : Number(row.tokens),
      costMicros: Number(row.cost_micros),
      priced: row.priced,
    })),
    durationMs,
  };
}

const NUMBER = /(?<![\w.])(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?\s?(%|thousand\b|million\b|billion\b|[kmb]n?\b)?/giu;
const SCALE: Record<string, number> = { k: 1e3, t: 1e3, m: 1e6, b: 1e9 };

// numbersIn reads each number that a chat answer states, with the half unit
// of its last written digit: "$9.99M" is 9,990,000 give or take 5,000.
export function numbersIn(text: string): { value: number; halfUnit: number }[] {
  const out: { value: number; halfUnit: number }[] = [];
  for (const match of text.replace(/\d{4}-\d{2}-\d{2}/g, " ").matchAll(NUMBER)) {
    const [, whole = "", fraction = "", unit = ""] = match;
    const base = Number(whole.replaceAll(",", "") + fraction);
    const scales = unit === "%" ? [1, 0.01] : [SCALE[unit.charAt(0).toLowerCase()] ?? 1];
    for (const scale of scales) {
      out.push({ value: base * scale, halfUnit: 0.5 * 10 ** -Math.max(fraction.length - 1, 0) * scale });
    }
  }
  return out;
}

// statesNumber says if the answer states the expected number: within the
// tolerance, or as a correct rounding of it to two digits or more.
export function statesNumber(text: string, expected: number, tolerance: number): boolean {
  const size = Math.abs(expected);
  return numbersIn(text).some(({ value, halfUnit }) => {
    const gap = Math.abs(value - size);
    return gap <= tolerance * size || (gap <= halfUnit && halfUnit <= 0.05 * size);
  });
}
