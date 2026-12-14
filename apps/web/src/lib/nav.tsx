"use client";

import { useEffect, useState } from "react";
import type { LucideIcon } from "lucide-react";
import {
  BookOpen,
  Database,
  ListChecks,
  MessageCircle,
  MonitorPlay,
  Settings,
  Users,
} from "lucide-react";

export type NavPage = {
  href: string;
  label: string;
  adminOnly?: boolean;
  /** The page belongs to the item, but the row of pages does not list it. */
  unlisted?: boolean;
};

export type NavDestination = {
  href: string;
  label: string;
  shortLabel: string;
  description?: string;
  icon: LucideIcon;
  adminOnly?: boolean;
  pages: NavPage[];
};

/** The Company menu. Each item holds the pages that belong to it. */
export const COMPANY_NAV: NavDestination[] = [
  {
    href: "/work",
    label: "Ask",
    shortLabel: "Ask",
    description: "Ask the server agent about company data",
    icon: MessageCircle,
    adminOnly: true,
    pages: [{ href: "/work", label: "Ask" }],
  },
  {
    href: "/admin/settings/graphjin",
    label: "Data",
    shortLabel: "Data",
    description: "Data sources and company connections",
    icon: Database,
    adminOnly: true,
    pages: [
      { href: "/admin/settings/graphjin", label: "Data sources" },
      { href: "/integrations", label: "Connections" },
      { href: "/admin/settings/data", label: "DeepORG server" },
    ],
  },
  {
    href: "/admin/users",
    label: "People",
    shortLabel: "People",
    description: "People, groups and rules",
    icon: Users,
    adminOnly: true,
    pages: [
      { href: "/admin/users", label: "People" },
      { href: "/admin/rules", label: "Rules" },
      { href: "/admin/access", label: "Access", unlisted: true },
    ],
  },
  {
    href: "/business-profile",
    label: "Knowledge",
    shortLabel: "Knowledge",
    description: "What every bot and the server agent read",
    icon: BookOpen,
    pages: [
      { href: "/business-profile", label: "Business profile", adminOnly: true },
      { href: "/skills", label: "Skills" },
      { href: "/memory", label: "Memory" },
      { href: "/library", label: "Library" },
    ],
  },
  {
    href: "/workflows",
    label: "Workflows",
    shortLabel: "Workflows",
    description: "Fixed steps on company data",
    icon: MonitorPlay,
    pages: [{ href: "/workflows", label: "Workflows" }],
  },
  {
    href: "/actions",
    label: "Activity",
    shortLabel: "Activity",
    description: "Approvals and workflow runs",
    icon: ListChecks,
    pages: [
      { href: "/actions", label: "Approvals" },
      { href: "/runs", label: "Runs" },
    ],
  },
  {
    href: "/admin/settings",
    label: "Setup",
    shortLabel: "Setup",
    description: "Model, limits, channels and security",
    icon: Settings,
    adminOnly: true,
    pages: [
      { href: "/admin/settings", label: "Setup" },
      { href: "/admin", label: "Overview", unlisted: true },
    ],
  },
];

/** The menu for one person: an item with no page that the person may open is left out. */
export function companyNav(isAdmin: boolean): NavDestination[] {
  return COMPANY_NAV.filter((item) => isAdmin || !item.adminOnly)
    .map((item) => {
      const pages = item.pages.filter((page) => isAdmin || !page.adminOnly);
      const first = pages.find((page) => !page.unlisted);
      return first ? { ...item, pages, href: pages.some((page) => page.href === item.href) ? item.href : first.href } : null;
    })
    .filter((item): item is NavDestination => item !== null);
}

/** The menu item that owns a path: the page with the longest matching address wins. */
export function companyItem(pathname: string, items: NavDestination[] = COMPANY_NAV): NavDestination | null {
  let best: { item: NavDestination; length: number } | null = null;
  for (const item of items) {
    for (const page of item.pages) {
      if (isActive(pathname, page.href) && (!best || page.href.length > best.length)) {
        best = { item, length: page.href.length };
      }
    }
  }
  return best?.item ?? null;
}

export function isActive(pathname: string, base: string) {
  if (base === "/") return pathname === "/";
  return pathname === base || pathname.startsWith(`${base}/`);
}

export function hideAppChrome(pathname: string) {
  return (
    pathname.startsWith("/signin") ||
    pathname.startsWith("/onboarding") ||
    isActive(pathname, "/chat") ||
    isActive(pathname, "/profile")
  );
}

export function useApprovalsCount(enabled = true) {
  const visualTest =
    process.env.NODE_ENV !== "production" &&
    process.env.NEXT_PUBLIC_VISUAL_TEST === "true";
  const [pending, setPending] = useState(visualTest ? 3 : 0);

  useEffect(() => {
    if (!enabled || visualTest) return;
    let cancelled = false;
    const tick = async () => {
      try {
        const res = await fetch("/api/v1/approvals?countOnly=true", {
          cache: "no-store",
        });
        if (cancelled || !res.ok) return;
        const data = (await res.json()) as { count?: number };
        setPending(data.count ?? 0);
      } catch {
        // Best effort; the badge simply stays at its last known value.
      }
    };

    void tick();
    const id = setInterval(tick, 30_000);
    return () => {
      cancelled = true;
      clearInterval(id);
    };
  }, [enabled, visualTest]);

  return pending;
}
