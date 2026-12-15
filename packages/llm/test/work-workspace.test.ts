import {
  access,
  mkdir,
  mkdtemp,
  readFile,
  readdir,
  rm,
  writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  ensureOrgWorkspace,
  fingerprintSkillTree,
  readSkillOrigin
} from "../src/work/workspace";

const cleanupPaths: string[] = [];
const ORIGINAL_NODE_ENV = process.env.NODE_ENV;

beforeEach(() => {
  process.env.OPENNEKO_SANDBOX_URL = "unix:///run/openneko/sandbox.sock";
});

afterEach(async () => {
  delete process.env.OPENNEKO_SANDBOX_URL;
  while (cleanupPaths.length > 0) {
    const path = cleanupPaths.pop();
    if (path) await rm(path, { recursive: true, force: true });
  }
  delete process.env.HOME;
  delete process.env.OPENNEKO_AGENT_HOME;
  delete process.env.OPENNEKO_HOST_WEB_DEV;
  delete process.env.OPENNEKO_STACK_MODE;
  delete process.env.NEXT_PUBLIC_DEMO;
  delete process.env.DEMO;
  if (ORIGINAL_NODE_ENV === undefined) delete process.env.NODE_ENV;
  else process.env.NODE_ENV = ORIGINAL_NODE_ENV;
});

describe("work workspace", () => {
  it.each(["xlsx", "docx", "pptx"])("seeds the %s skill from the sandbox recipe without its packages or tests", async (name) => {
    const home = await mkdtemp(join(tmpdir(), "neko-work-home-"));
    cleanupPaths.push(home);
    process.env.HOME = home;

    const workspace = await ensureOrgWorkspace("org-test");
    const recipe = join(__dirname, "..", "..", "..", "recipes", "sandbox", "skills", name);
    const seeded = join(workspace.skillsRoot, name);
    expect(await readFile(join(seeded, "SKILL.md"), "utf8")).toBe(await readFile(join(recipe, "SKILL.md"), "utf8"));
    expect((await readdir(join(seeded, "scripts"))).sort()).toEqual(["lib", `${name}.cjs`].sort());
    expect(await readdir(seeded)).not.toContain("node_modules");
    expect(await readdir(workspace.skillsRoot)).not.toContain("node_modules");
    expect(await readdir(workspace.skillsRoot)).not.toContain("test");
  }, 30_000);

  it("supports an isolated agent home in explicit host-web development mode", async () => {
    const agentHome = await mkdtemp(join(tmpdir(), "neko-agent-home-"));
    cleanupPaths.push(agentHome);
    process.env.OPENNEKO_AGENT_HOME = agentHome;
    process.env.OPENNEKO_HOST_WEB_DEV = "1";
    process.env.NODE_ENV = "development";

    const workspace = await ensureOrgWorkspace("org-test");
    expect(workspace.orgRoot).toBe(
      join(agentHome, ".config", "openneko", "agents", "orgs", "org-test"),
    );
  }, 30_000);

  it.each([
    ["production", { NODE_ENV: "production" }],
    ["demo stack", { NODE_ENV: "development", OPENNEKO_STACK_MODE: "demo" }],
    ["demo UI", { NODE_ENV: "development", NEXT_PUBLIC_DEMO: "true" }],
  ])("ignores the host-web agent home in %s mode", async (_label, mode) => {
    const home = await mkdtemp(join(tmpdir(), "neko-work-home-"));
    const agentHome = await mkdtemp(join(tmpdir(), "neko-agent-home-"));
    cleanupPaths.push(home, agentHome);
    process.env.HOME = home;
    process.env.OPENNEKO_AGENT_HOME = agentHome;
    process.env.OPENNEKO_HOST_WEB_DEV = "1";
    Object.assign(process.env, mode);

    const workspace = await ensureOrgWorkspace("org-test");
    expect(workspace.orgRoot).toBe(
      join(home, ".config", "openneko", "agents", "orgs", "org-test"),
    );
  }, 30_000);

  it("seeds built-in skills into the org workspace", async () => {
    const home = await mkdtemp(join(tmpdir(), "neko-work-home-"));
    cleanupPaths.push(home);
    process.env.HOME = home;

    const workspace = await ensureOrgWorkspace("org-test");
    const skills = await readdir(workspace.skillsRoot);
    expect(skills).not.toContain("records");
    expect(skills).toContain("skill-creator");
    expect(skills).toContain("pdf");
  }, 30_000);
});
