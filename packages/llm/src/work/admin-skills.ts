export const ADMIN_ONLY_SKILLS: ReadonlySet<string> = new Set();

/**
 * The skill names a run may load. An admin's web run keeps its entitlement
 * list; any other run loses the admin-only skills. No skill is admin-only now.
 */
export function runSkillScope(
  held: readonly string[] | null | undefined,
  installed: readonly string[],
  admin: boolean,
): string[] | undefined {
  if (admin) return held ? [...held] : undefined;
  return (held ?? installed).filter((name) => !ADMIN_ONLY_SKILLS.has(name));
}
