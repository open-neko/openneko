import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { fingerprintSkillTree } from "./workspace";

const SKILL_OVERLAYS_DIR = "skill-overlays";
const LEARNED_FILE = "LEARNED.md";
type LearnedOverlayStatus = "applied" | "stale" | "disabled";

type LearnedOverlay = {
  skillName: string;
  baseHash: string;
  status: LearnedOverlayStatus;
  learnEventId?: string;
  body: string;
};

function skillOverlayDir(orgRoot: string, skillName: string): string {
  return join(orgRoot, SKILL_OVERLAYS_DIR, skillName);
}

async function readLearnedOverlay(
  orgRoot: string,
  skillName: string,
): Promise<LearnedOverlay | null> {
  try {
    const raw = await readFile(
      join(skillOverlayDir(orgRoot, skillName), LEARNED_FILE),
      "utf8",
    );
    return parseLearnedMarkdown(raw, skillName);
  } catch {
    return null;
  }
}

async function overlayAppliesToBase(
  overlay: LearnedOverlay | null,
  baseHash: string,
): Promise<boolean> {
  if (!overlay) return false;
  if (overlay.status === "disabled") return false;
  return overlay.status === "applied" && overlay.baseHash === baseHash;
}

export async function fingerprintEffectiveSkill(
  orgRoot: string,
  skillName: string,
  baseDir: string,
): Promise<string> {
  const baseHash = await fingerprintSkillTree(baseDir);
  const overlay = await readLearnedOverlay(orgRoot, skillName);
  if (!(await overlayAppliesToBase(overlay, baseHash))) return baseHash;
  return createHash("sha256")
    .update(baseHash)
    .update("\0")
    .update(overlay!.body)
    .digest("hex");
}

function parseLearnedMarkdown(
  raw: string,
  fallbackName: string,
): LearnedOverlay | null {
  const match = raw.match(/^---\s*\n([\s\S]*?)\n---\s*\n?([\s\S]*)$/);
  if (!match) return null;
  const fm = match[1] ?? "";
  const body = (match[2] ?? "").trim();
  const baseHash = scalar(fm, "base_hash");
  if (!baseHash) return null;
  const status = scalar(fm, "status") ?? "applied";
  if (status !== "applied" && status !== "stale" && status !== "disabled") {
    return null;
  }
  return {
    skillName: scalar(fm, "skill_name") || fallbackName,
    baseHash,
    status,
    ...(scalar(fm, "learn_event_id")
      ? { learnEventId: scalar(fm, "learn_event_id") }
      : {}),
    body,
  };
}

function scalar(frontmatter: string, key: string): string | undefined {
  const match = frontmatter.match(new RegExp(`^${key}:\\s*(.+)$`, "m"));
  return match?.[1]?.trim();
}
