import type { BadgeVariant } from "@/components/ui/badge";

export type PackStatusSummary = { status: string; version: string; sourceUnreachable?: string; availableVersion?: string };

/** The state that the header of a pack shows, from its status. */
export function packHeader(status: PackStatusSummary | null, reviewed?: string): { badge: string; tone: BadgeVariant; unreachable?: string } {
  const installed = status?.status === "installed";
  const unreachable = reviewed ?? (installed ? status?.sourceUnreachable : undefined);
  if (unreachable) return { badge: "Cannot connect", tone: "danger", unreachable };
  if (installed) return { badge: "Installed", tone: "success" };
  if (status?.status === "failed") return { badge: "Install failed", tone: "danger" };
  return { badge: "Not installed", tone: "muted" };
}
