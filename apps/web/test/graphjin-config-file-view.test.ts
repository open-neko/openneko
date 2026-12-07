import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import { ConfigFileView } from "../src/app/admin/settings/graphjin/ConfigFileView";
import { ConfigDescription } from "../src/app/admin/settings/graphjin/ConfigDescription";
import { changedLines, diffLines } from "../src/app/admin/settings/graphjin/ConfigHistory";
import { writeConfig, type WriteState } from "../src/app/admin/settings/graphjin/configWrite";
import { WriteStatus } from "../src/app/admin/settings/graphjin/WriteStatus";

function render(node: ReturnType<typeof createElement>) {
  return renderToStaticMarkup(createElement("div", null, node));
}

it("shows the admin the version, the state and the YAML, read-only", () => {
  const html = render(
    createElement(ConfigFileView, {
      view: {
        version: "sha256:4f2a",
        yaml: "databases:\n  shop:\n    host: db.internal\n    password: '[REDACTED]'\n",
        error: null,
        state: { state: "running", reason: null, since: "2026-11-11T08:00:00Z", restarts: 0 },
      },
    }),
  );
  expect(html).toContain("sha256:4f2a");
  expect(html).toContain("GraphJin is running.");
  expect(html).toContain("openneko graphjin put");
  expect(html).toContain("host: db.internal");
  expect(html).not.toMatch(/<(input|textarea|form)\b/);
});

it("shows the config error and the restart reason", () => {
  const html = render(
    createElement(ConfigFileView, {
      view: {
        version: null,
        yaml: null,
        error: "the store holds no configuration",
        state: { state: "restarting", reason: "dial failed", since: null, restarts: 2 },
      },
    }),
  );
  expect(html).toContain("OpenNeko could not show the config: the store holds no configuration.");
  expect(html).toContain("GraphJin is restarting: dial failed");
});

it("describes each source and names a source that failed", () => {
  const html = render(
    createElement(ConfigDescription, {
      descriptions: [
        { source: { id: "1", name: "down" }, error: "connection refused", summary: null },
        {
          source: { id: "2", name: "erp" },
          error: null,
          summary: { sources: [{ name: "erp", kind: "database", sentences: ["A PostgreSQL source."] }], roles: [] },
        },
      ],
    }),
  );
  expect(html).toContain("OpenNeko could not read this config: connection refused");
  expect(html).toContain("Database · erp");
  expect(html).toContain("A PostgreSQL source.");
});

it("diffs two configs by line and keeps two lines around each change", () => {
  const before = ["a: 1", "b: 2", "c: 3", "d: 4", "e: 5", "f: 6", "g: 7", "h: 8"].join("\n") + "\n";
  const after = before.replace("d: 4", "d: 40").replace("h: 8\n", "h: 8\ni: 9\n");
  const shown = changedLines(diffLines(before, after)).map((line) => (line ? `${line.sign}${line.text}` : "..."));
  expect(shown).toEqual([" b: 2", " c: 3", "-d: 4", "+d: 40", " e: 5", " f: 6", " g: 7", " h: 8", "+i: 9"]);
  expect(changedLines(diffLines(before, before))).toEqual([]);
  expect(diffLines("", "a: 1\n")).toEqual([{ sign: "+", text: "a: 1" }]);
});

afterEach(() => vi.unstubAllGlobals());

async function write(status: number, reply: unknown): Promise<WriteState[]> {
  vi.stubGlobal("fetch", async () => new Response(JSON.stringify(reply), { status }));
  const states: WriteState[] = [];
  await writeConfig("/api/v1/admin/graphjin/sources", { action: "remove_source", name: "erp" }, (state) => states.push(state));
  return states;
}

it("reports a write as saving, then as served by GraphJin", async () => {
  const states = await write(200, { ok: true, result: { version: "v7", changed: true } });
  expect(states.map((state) => state.kind)).toEqual(["saving", "loaded"]);
  expect(render(createElement(WriteStatus, { state: states[1] }))).toContain("GraphJin serves version v7");
});

it("says that the old configuration is back after a failed reload", async () => {
  const states = await write(409, { error: "GraphJin could not reach the database", restored: true });
  expect(states[1]).toEqual({ kind: "failed", message: "GraphJin could not reach the database", restored: true });
  const html = render(createElement(WriteStatus, { state: states[1] }));
  expect(html).toContain("The old configuration is back.");
  expect(html).toContain("GraphJin could not reach the database");
});

it("says that a refused change was not saved", async () => {
  const states = await write(400, { error: "a source named \"erp\" already exists" });
  expect(render(createElement(WriteStatus, { state: states[1] }))).toContain("Not saved.");
});
