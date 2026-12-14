import { createHash } from "node:crypto";
import type { Dirent } from "node:fs";
import {
  cp,
  mkdir,
  readdir,
  readFile,
  readlink,
  rm,
  writeFile,
} from "node:fs/promises";
import { constants as fsConstants, existsSync } from "node:fs";
import { access } from "node:fs/promises";
import { homedir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import type { AgentWorkspace } from "../agent-backend";
import { skillRunnable } from "./sandbox-service";

function resolveBuiltinSkillsRoot(
  moduleUrl = import.meta.url,
  configuredRoot = process.env.OPENNEKO_BUILTIN_SKILLS_ROOT,
  pathExists: (candidate: string) => boolean = existsSync,
): string {
  if (configuredRoot?.trim()) return resolve(configuredRoot);

  const moduleDir = dirname(fileURLToPath(moduleUrl));
  // esbuild collapses this module into /app/agent-entry.js in the sandbox
  // image, alongside assets/. Source and server builds retain the package
  // layout and use the second candidate.
  const bundled = resolve(moduleDir, "assets", "builtin-skills");
  if (pathExists(bundled)) return bundled;
  return resolve(
    // Without the tracer hint, Next treats the dynamic package-relative read
    // as a request to include the entire monorepo in every server route's NFT
    // closure.
    /* turbopackIgnore: true */ moduleDir,
    "..",
    "..",
    "assets",
    "builtin-skills",
  );
}

function resolveSandboxSkillsRoot(
  moduleUrl = import.meta.url,
  configuredRoot = process.env.OPENNEKO_SANDBOX_SKILLS_ROOT,
  pathExists: (candidate: string) => boolean = existsSync,
): string {
  if (configuredRoot?.trim()) return resolve(configuredRoot);
  const moduleDir = dirname(fileURLToPath(moduleUrl));
  const candidates = [
    resolve(moduleDir, "assets", "sandbox-skills"),
    resolve(/* turbopackIgnore: true */ moduleDir, "..", "..", "assets", "sandbox-skills"),
    resolve(/* turbopackIgnore: true */ moduleDir, "..", "..", "..", "..", "recipes", "sandbox", "skills"),
  ];
  return candidates.find((candidate) => pathExists(candidate)) ?? candidates[0];
}

const SKILL_ORIGIN_FILE = ".openneko-origin";

type SkillOriginRecord = {
  kind: "builtin";
  sourceHash: string;
};

const BUILTIN_SKILLS_ROOT = resolveBuiltinSkillsRoot();
const SANDBOX_SKILLS_ROOT = resolveSandboxSkillsRoot();

function bundledSkillDir(name: string): string {
  const sandboxCopy = join(SANDBOX_SKILLS_ROOT, name);
  return existsSync(join(sandboxCopy, "SKILL.md")) ? sandboxCopy : join(BUILTIN_SKILLS_ROOT, name);
}

async function bundledSkillNames(): Promise<string[]> {
  const names = new Set<string>();
  for (const entry of await readdir(BUILTIN_SKILLS_ROOT, { withFileTypes: true })) {
    if (entry.isDirectory()) names.add(entry.name);
  }
  for (const entry of await readdir(SANDBOX_SKILLS_ROOT, { withFileTypes: true }).catch(() => [] as Dirent[])) {
    if (entry.isDirectory() && existsSync(join(SANDBOX_SKILLS_ROOT, entry.name, "SKILL.md"))) names.add(entry.name);
  }
  return [...names].sort();
}

function useHostWebDevelopmentHome(): boolean {
  return (
    process.env.OPENNEKO_HOST_WEB_DEV === "1" &&
    process.env.NODE_ENV === "development" &&
    process.env.OPENNEKO_STACK_MODE !== "demo" &&
    process.env.NEXT_PUBLIC_DEMO !== "true" &&
    process.env.DEMO !== "true"
  );
}

function getHome(): string {
  const developmentHome = useHostWebDevelopmentHome()
    ? process.env.OPENNEKO_AGENT_HOME?.trim()
    : undefined;
  return developmentHome || process.env.HOME || homedir();
}

function safeSegment(raw: string): string {
  return raw.replace(/[^a-zA-Z0-9._-]/g, "_");
}

export function getOrgAgentRoot(orgId: string): string {
  return join(
    getHome(),
    ".config",
    "openneko",
    "agents",
    "orgs",
    safeSegment(orgId),
  );
}

type OrgWorkspaceRoots = Omit<
  AgentWorkspace,
  "threadUploadsRoot" | "runRoot" | "artifactRoot" | "binRoot"
>;

export async function ensureOrgWorkspace(orgId: string): Promise<OrgWorkspaceRoots> {
  const orgRoot = getOrgAgentRoot(orgId);
  const skillsRoot = join(orgRoot, "skills");
  const memoryRoot = join(orgRoot, "memory");
  const knowledgeRoot = join(orgRoot, "knowledge");
  const uploadsRoot = join(orgRoot, "uploads");
  const runsRoot = join(orgRoot, "runs");
  const skillOverlaysRoot = join(orgRoot, "skill-overlays");

  for (const dir of [
    orgRoot,
    skillsRoot,
    memoryRoot,
    knowledgeRoot,
    uploadsRoot,
    runsRoot,
    skillOverlaysRoot,
  ]) {
    await mkdir(dir, { recursive: true });
  }

  await materializeBuiltinSkills(skillsRoot);
  await ensureKnowledgeFiles(knowledgeRoot);

  return {
    orgRoot,
    skillsRoot,
    memoryRoot,
    knowledgeRoot,
    uploadsRoot,
    runsRoot,
  };
}

// Parse SKILL.md frontmatter from each skill dir. Used to build a catalog for
// the agent prompt and skill catalog.

/**
 * Make image-baked skills available at the workspace path agents see.
 * Existing directories win, so an organization-created skill or a modified
 * built-in skill can override the image copy by name.
 */
async function materializeBuiltinSkills(
  skillsRoot: string,
  allowedSkills?: readonly string[],
): Promise<void> {
  await mkdir(skillsRoot, { recursive: true });
  await removeRetiredBuiltinSkills(skillsRoot);
  await seedBuiltinSkills(skillsRoot, allowedSkills);
}

const RETIRED_BUILTIN_SKILLS: readonly string[] = [
  "3-statement-model",
  "comps-analysis",
  "dcf-model",
  "document-extraction",
  "docx",
  "excel-author",
  "internal-comms",
  "lbo-model",
  "merger-model",
  "pdf",
  "pptx",
  "pptx-author",
  "xlsx",
];

/**
 * Removes unchanged seeded copies of retired built-ins, so a later built-in
 * with the same name seeds fresh. A changed copy stays as the org's own skill.
 */
async function removeRetiredBuiltinSkills(skillsRoot: string): Promise<void> {
  for (const name of RETIRED_BUILTIN_SKILLS) {
    const dir = join(skillsRoot, name);
    const origin = await readSkillOrigin(dir);
    if (!origin) continue;
    if ((await fingerprintSkillTree(dir).catch(() => "")) !== origin.sourceHash) continue;
    const bundled = bundledSkillDir(name);
    if (existsSync(bundled) && origin.sourceHash === (await builtinFingerprint(name, bundled))) continue;
    await rm(dir, { recursive: true, force: true });
  }
}

const builtinSkillFingerprints = new Map<string, Promise<string>>();

export async function fingerprintSkillTree(root: string): Promise<string> {
  const hash = createHash("sha256");
  const visit = async (dir: string, prefix: string): Promise<void> => {
    const entries = await readdir(dir, { withFileTypes: true });
    entries.sort((a, b) => a.name.localeCompare(b.name));
    for (const entry of entries) {
      if (!prefix && entry.name === SKILL_ORIGIN_FILE) continue;
      const rel = prefix ? `${prefix}/${entry.name}` : entry.name;
      const absolute = join(dir, entry.name);
      if (entry.isDirectory()) {
        hash.update(`d:${rel}\0`);
        await visit(absolute, rel);
      } else if (entry.isSymbolicLink()) {
        hash.update(`l:${rel}\0${await readlink(absolute)}\0`);
      } else if (entry.isFile()) {
        hash.update(`f:${rel}\0`);
        hash.update(await readFile(absolute));
        hash.update("\0");
      }
    }
  };
  await visit(root, "");
  return hash.digest("hex");
}

export async function readSkillOrigin(
  skillDir: string,
): Promise<SkillOriginRecord | null> {
  try {
    const raw = await readFile(join(skillDir, SKILL_ORIGIN_FILE), "utf8");
    const parsed = JSON.parse(raw) as Partial<SkillOriginRecord>;
    if (parsed.kind !== "builtin") return null;
    if (typeof parsed.sourceHash !== "string" || !parsed.sourceHash) return null;
    return { kind: "builtin", sourceHash: parsed.sourceHash };
  } catch {
    return null;
  }
}

async function writeBuiltinOrigin(
  skillDir: string,
  sourceHash: string,
): Promise<void> {
  await writeFile(
    join(skillDir, SKILL_ORIGIN_FILE),
    `${JSON.stringify({ kind: "builtin", sourceHash } satisfies SkillOriginRecord)}\n`,
    "utf8",
  );
}

function builtinFingerprint(name: string, root: string): Promise<string> {
  let pending = builtinSkillFingerprints.get(name);
  if (!pending) {
    pending = fingerprintSkillTree(root);
    builtinSkillFingerprints.set(name, pending);
  }
  return pending;
}

async function seedBuiltinSkills(skillsRoot: string, allowedSkills?: readonly string[]): Promise<void> {
  const allowed = allowedSkills ? new Set(allowedSkills) : null;
  for (const name of await bundledSkillNames()) {
    if (allowed && !allowed.has(name)) continue;
    if (!skillRunnable(name)) continue;
    const dest = join(skillsRoot, name);
    try {
      await access(dest, fsConstants.F_OK);
      continue;
    } catch {
      const source = bundledSkillDir(name);
      await cp(source, dest, {
        recursive: true,
        errorOnExist: false,
      });
      const sourceHash = await builtinFingerprint(name, source);
      await writeBuiltinOrigin(dest, sourceHash);
    }
  }
}

async function ensureKnowledgeFiles(root: string): Promise<void> {
  const files: Array<[string, string]> = [
    [
      join(root, "INDEX.md"),
      [
        "# OpenNeko Knowledge",
        "",
        "This directory is reserved for org-specific durable knowledge files.",
        "Use these paths when you need reusable facts beyond the active chat.",
        "",
        "- schema.json",
        "- insights.json",
        "- syntax.json",
      ].join("\n"),
    ],
    [join(root, "schema.json"), "{}\n"],
    [join(root, "insights.json"), "{}\n"],
    [join(root, "syntax.json"), "{}\n"],
  ];

  for (const [path, content] of files) {
    try {
      await access(path, fsConstants.F_OK);
    } catch {
      await writeFile(path, content, "utf8");
    }
  }
}
