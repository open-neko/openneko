import type { BadgeVariant } from "@/components/ui/badge";

export type PackStatusSummary = { status: string; version: string; lastError?: string | null; sourceUnreachable?: string; availableVersion?: string };

/** The version that the header of a pack shows: the installed one, with a newer bundled one as an update. */
export function packVersion(status: PackStatusSummary | null, bundled: string): { version: string; update?: string } {
  if (status?.status !== "installed") return { version: bundled };
  return status.availableVersion ? { version: status.version, update: `Version ${status.availableVersion} is available.` } : { version: status.version };
}

/** The state that the header of a pack shows, from its status. */
export function packHeader(status: PackStatusSummary | null, reviewed?: string): { badge: string; tone: BadgeVariant; unreachable?: string; lastError?: string } {
  const installed = status?.status === "installed";
  const unreachable = reviewed ?? (installed ? status?.sourceUnreachable : undefined);
  if (unreachable) return { badge: "Cannot connect", tone: "danger", unreachable };
  const lastError = status?.lastError ? { lastError: status.lastError } : {};
  if (installed) return { badge: "Installed", tone: "success", ...lastError };
  if (status?.status === "failed") return { badge: "Install failed", tone: "danger", ...lastError };
  return { badge: "Not installed", tone: "muted", ...lastError };
}

/** The label of the button that switches between the installed version and a newer one, or nothing when no newer version exists. */
export function packUpdateLabel(status: PackStatusSummary | null, operation: string): string | undefined {
  if (operation === "upgrade") return "Edit installed version";
  return status?.status === "installed" && status.availableVersion ? "Review available update" : undefined;
}
