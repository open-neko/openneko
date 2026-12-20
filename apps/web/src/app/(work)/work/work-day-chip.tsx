"use client";

import { Badge } from "@/components/ui/badge";

function startOfDay(date: Date) {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime();
}

export function sameLocalDay(a: string, b: string) {
  return startOfDay(new Date(a)) === startOfDay(new Date(b));
}

export function dayLabel(value: string, now: Date = new Date()) {
  const date = new Date(value);
  const days = Math.round((startOfDay(now) - startOfDay(date)) / 86_400_000);
  if (days === 0) return "Today";
  if (days === 1) return "Yesterday";
  const sameYear = date.getFullYear() === now.getFullYear();
  return new Intl.DateTimeFormat(undefined, sameYear ? { day: "numeric", month: "long" } : { day: "numeric", month: "long", year: "numeric" }).format(date);
}

export function DayChip({ value }: { value: string }) {
  return (
    <div className="chat-day-chip" role="separator">
      <Badge variant="secondary">
        <time dateTime={value}>{dayLabel(value)}</time>
      </Badge>
    </div>
  );
}
