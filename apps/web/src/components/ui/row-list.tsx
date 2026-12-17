import type { ComponentPropsWithoutRef, ReactNode } from "react";
import Link from "next/link";
import { cn } from "@/lib/cn";

type RowListProps = ComponentPropsWithoutRef<"ul"> & {
  framed?: boolean;
};

export function RowList({ framed = false, className, ...props }: RowListProps) {
  return (
    <ul
      data-slot="row-list"
      data-framed={framed ? "" : undefined}
      className={cn(
        "m-0 flex min-w-0 list-none flex-col p-0 [&>li+li]:border-t [&>li+li]:border-border",
        framed && "overflow-hidden rounded-card border border-border bg-card shadow-soft",
        className,
      )}
      {...props}
    />
  );
}

type RowProps = Omit<ComponentPropsWithoutRef<"li">, "title"> & {
  title: ReactNode;
  meta?: ReactNode;
  leading?: ReactNode;
  trailing?: ReactNode;
  clampTitle?: boolean;
  href?: string;
  download?: string;
  onSelect?: () => void;
};

const rowLayout =
  "flex min-h-[var(--control-touch)] min-w-0 items-center gap-3 py-2.5 text-text no-underline [[data-framed]>li>&]:px-4 [[data-framed]>&]:px-4";

export function Row({
  title,
  meta,
  leading,
  trailing,
  clampTitle = false,
  href,
  download,
  onSelect,
  className,
  ...props
}: RowProps) {
  const body = (
    <>
      {leading ? <span className="flex shrink-0 items-center">{leading}</span> : null}
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span
          data-slot="row-title"
          className={cn("font-medium [overflow-wrap:anywhere]", clampTitle && "line-clamp-2")}
        >
          {title}
        </span>
        {meta ? (
          <span data-slot="row-meta" className="text-ui-body-sm text-text2">
            {meta}
          </span>
        ) : null}
      </span>
      {trailing ? (
        <span className="flex shrink-0 items-center gap-2 text-ui-body-sm text-text2">{trailing}</span>
      ) : null}
    </>
  );
  const linkClass = cn(
    rowLayout,
    "transition-colors hover:bg-neutral-soft focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent",
  );
  if (onSelect) {
    return (
      <li data-slot="row" className={className} {...props}>
        <button type="button" className={cn(linkClass, "w-full cursor-pointer border-0 bg-transparent text-left font-body")} onClick={onSelect}>
          {body}
        </button>
      </li>
    );
  }
  if (href) {
    return (
      <li data-slot="row" className={className} {...props}>
        {download !== undefined ? (
          <a className={linkClass} href={href} download={download}>
            {body}
          </a>
        ) : (
          <Link className={linkClass} href={href}>
            {body}
          </Link>
        )}
      </li>
    );
  }
  return (
    <li data-slot="row" className={cn(rowLayout, className)} {...props}>
      {body}
    </li>
  );
}
