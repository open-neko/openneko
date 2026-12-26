import { mkdir, writeFile } from "node:fs/promises";
import { resolve } from "node:path";

// writeWorkSkill writes the SKILL.md of one skill into the skills folder of
// the episode's company.
export async function writeWorkSkill(
  skillsRoot: string,
  draft: { name: string; description: string; body: string },
): Promise<{ name: string; skillPath: string }> {
  if (!/^[a-z0-9]+(-[a-z0-9]+)*$/.test(draft.name)) {
    throw new Error("Skill name must use lowercase letters, numbers, and hyphens only.");
  }
  const skillPath = resolve(skillsRoot, draft.name);
  await mkdir(skillPath, { recursive: true });
  await writeFile(
    resolve(skillPath, "SKILL.md"),
    `---\nname: ${draft.name}\ndescription: ${JSON.stringify(draft.description.trim())}\n---\n\n${draft.body.trim()}\n`,
    "utf8",
  );
  return { name: draft.name, skillPath };
}
