"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useState } from "react";
import { ChevronRight, Ellipsis, MessageCircle, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import {
  companyItem,
  companyNav,
  hideAppChrome,
  useApprovalsCount,
  type NavDestination,
} from "@/lib/nav";

type OpenSheet = "more" | null;

const CHATS: NavDestination = { href: "/chat", label: "Back to chats", shortLabel: "Chats", icon: MessageCircle, pages: [] };
const DOCK = ["/workflows", "/actions"];

function DockLink({
  item,
  active,
  pending = 0,
  onNavigate,
}: {
  item: NavDestination;
  active: boolean;
  pending?: number;
  onNavigate: () => void;
}) {
  const Icon = item.icon;

  return (
    <Link
      href={item.href}
      className={`cdock-item${active ? " is-active" : ""}`}
      aria-current={active ? "page" : undefined}
      onClick={onNavigate}
    >
      <Icon aria-hidden="true" strokeWidth={1.9} />
      <span className="cdock-lbl">{item.shortLabel}</span>
      {item.href === "/actions" && pending > 0 ? (
        <span
          className="cdock-badge tabular-nums"
          aria-label={`${pending} pending`}
        >
          {pending > 99 ? "99+" : pending}
        </span>
      ) : null}
    </Link>
  );
}

export default function CommandDock() {
  const pathname = usePathname() ?? "/";
  const hidden = hideAppChrome(pathname);
  const pending = useApprovalsCount(!hidden);
  const [openSheet, setOpenSheet] = useState<OpenSheet>(null);
  const [session, setSession] = useState<{
    resolved: boolean;
    signedIn: boolean;
    role: "admin" | "member" | null;
  }>({ resolved: false, signedIn: false, role: null });
  useEffect(() => {
    if (hidden) return;
    let cancelled = false;
    (async () => {
      try {
        const response = await fetch("/api/v1/auth/session", {
          cache: "no-store",
        });
        if (!response.ok || cancelled) return;
        const data = (await response.json()) as {
          user: { id: string } | null;
          role: "admin" | "member" | null;
        };
        setSession({
          resolved: true,
          signedIn: Boolean(data.user),
          role: data.role,
        });
      } catch {
        // Keep member-only controls absent until identity is known.
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [hidden]);

  function closeSheet() {
    setOpenSheet(null);
  }

  if (hidden) return null;

  const items = companyNav(session.resolved && session.role !== "member");
  const current = companyItem(pathname, items);
  const dockItems = items.filter((item) => DOCK.includes(item.href));
  const secondaryNav = items.filter((item) => !DOCK.includes(item.href));
  const moreActive = secondaryNav.some((item) => item.label === current?.label);
  return (
    <Sheet
      open={openSheet === "more"}
      onOpenChange={(open) => setOpenSheet(open ? "more" : null)}
    >
      <div className="cdock-wrap">
        <SheetContent
          id={`cdock-${openSheet}-sheet`}
          className={`cdock-sheet is-${openSheet}`}
          side="bottom"
          showCloseButton={false}
          overlayClassName="cdock-scrim"
        >
          <div className="cdock-sheet-grab" aria-hidden="true" />
          <SheetHeader className="cdock-sheet-head">
            <div>
              <SheetTitle>More</SheetTitle>
              <SheetDescription>
                The other parts of the Company menu.
              </SheetDescription>
            </div>
            <SheetClose asChild>
              <Button
                variant="ghost"
                type="button"
                className="cdock-sheet-close"
                aria-label="Close"
              >
                <X aria-hidden="true" strokeWidth={2} />
              </Button>
            </SheetClose>
          </SheetHeader>

          <>
            <nav className="cdock-sheet-list" aria-label="More destinations">
              {secondaryNav.map((item) => {
                const active = item.label === current?.label;
                const Icon = item.icon;
                return (
                  <Link
                    key={item.href}
                    href={item.href}
                    onClick={closeSheet}
                    aria-current={active ? "page" : undefined}
                    className={`cdock-sheet-row${active ? " is-active" : ""}`}
                  >
                    <span className="cdock-sheet-icon">
                      <Icon aria-hidden="true" strokeWidth={1.9} />
                    </span>
                    <span className="cdock-sheet-copy">
                      <span className="cdock-sheet-label">{item.label}</span>
                      <span className="cdock-sheet-desc">
                        {item.description}
                      </span>
                    </span>
                    <ChevronRight
                      className="cdock-sheet-chevron"
                      aria-hidden="true"
                    />
                  </Link>
                );
              })}
            </nav>
          </>
        </SheetContent>

        <nav className="cdock" aria-label="Primary navigation">
          <DockLink item={CHATS} active={false} onNavigate={closeSheet} />
          {dockItems.map((item) => (
            <DockLink
              key={item.href}
              item={item}
              active={item.label === current?.label}
              pending={item.href === "/actions" ? pending : 0}
              onNavigate={closeSheet}
            />
          ))}

          <SheetTrigger asChild>
            <Button
              variant="ghost"
              type="button"
              className={`cdock-item${moreActive || openSheet === "more" ? " is-active" : ""}`}
            >
              <Ellipsis aria-hidden="true" strokeWidth={2.2} />
              <span className="cdock-lbl">More</span>
            </Button>
          </SheetTrigger>
        </nav>
      </div>
    </Sheet>
  );
}
