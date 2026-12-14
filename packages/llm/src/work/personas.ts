import { db, operator_profile } from "@neko/db";

/**
 * CV3 — personas. The agent reads a compiled, persona-shaped brief as an
 * <operator-profile> prompt block: who it's working for, their role
 * shape, and what they care about. Raw onboarding answers never enter
 * the prompt (per CONTEXT_VERSIONING §13 — don't inject raw answers);
 * the brief is the curated compilation.
 */
type OperatorProfile = {
  id: string;
  orgId: string;
  /** '' = the org-default persona (solo profile / unlinked channels). */
  userId: string;
  displayName: string | null;
  /** Free-text role shape ("CFO", "Head of Ops", …) — not a closed enum. */
  roleTemplate: string;
  focusAreas: string[];
  answers: Record<string, unknown>;
  briefMd: string;
};

function toProfile(row: typeof operator_profile.$inferSelect): OperatorProfile {
  return {
    id: row.id,
    orgId: row.org_id,
    userId: row.user_id,
    displayName: row.display_name,
    roleTemplate: row.role_template,
    focusAreas: row.focus_areas,
    answers: row.answers as Record<string, unknown>,
    briefMd: row.brief_md,
  };
}

export async function upsertOperatorProfile(input: {
  orgId: string;
  userId?: string | null;
  displayName?: string | null;
  roleTemplate?: string;
  focusAreas?: string[];
  answers?: Record<string, unknown>;
  briefMd?: string;
}): Promise<OperatorProfile> {
  const userId = input.userId ?? "";
  const [row] = await db()
    .insert(operator_profile)
    .values({
      org_id: input.orgId,
      user_id: userId,
      display_name: input.displayName ?? null,
      role_template: input.roleTemplate ?? "",
      focus_areas: input.focusAreas ?? [],
      answers: input.answers ?? {},
      brief_md: input.briefMd ?? "",
    })
    .onConflictDoUpdate({
      target: [operator_profile.org_id, operator_profile.user_id],
      set: {
        ...(input.displayName !== undefined
          ? { display_name: input.displayName }
          : {}),
        ...(input.roleTemplate !== undefined
          ? { role_template: input.roleTemplate }
          : {}),
        ...(input.focusAreas !== undefined
          ? { focus_areas: input.focusAreas }
          : {}),
        ...(input.answers !== undefined ? { answers: input.answers } : {}),
        ...(input.briefMd !== undefined ? { brief_md: input.briefMd } : {}),
        updated_at: new Date(),
      },
    })
    .returning();
  return toProfile(row);
}
