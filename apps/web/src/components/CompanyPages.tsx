"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { companyItem, companyNav, hideAppChrome, isActive } from "@/lib/nav";

/** The row of pages that belong to the open item of the Company menu. */
export default function CompanyPages({ isAdmin }: { isAdmin: boolean }) {
  const pathname = usePathname() ?? "/";
  if (hideAppChrome(pathname)) return null;
  const item = companyItem(pathname, companyNav(isAdmin));
  const pages = item?.pages.filter((page) => !page.unlisted) ?? [];
  if (pages.length < 2) return null;
  const open = pages
    .filter((page) => isActive(pathname, page.href))
    .sort((a, b) => b.href.length - a.href.length)[0];
  return (
    <nav className="company-pages" aria-label={item!.label}>
      {pages.map((page) => (
        <Link
          key={page.href}
          href={page.href}
          className={`company-page${page === open ? " is-active" : ""}`}
          aria-current={page === open ? "page" : undefined}
        >
          {page.label}
        </Link>
      ))}
    </nav>
  );
}
