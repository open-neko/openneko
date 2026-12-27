"use client";

import { useEffect, useState } from "react";
import type { BotSummary } from "@/lib/bots";

/**
 * The line that the bot of the home wrote for this person. The server writes
 * it again when the day or a coworker changes, and the list of bots loads
 * again when the new line is ready.
 */
export function useHomeLine(bots: BotSummary[] | null): string {
  const [line, setLine] = useState("");
  useEffect(() => {
    if (bots === null) return;
    let cancelled = false;
    fetch("/api/v1/bots/home-line")
      .then((res) => (res.ok ? res.json() : null))
      .then((data: { line?: string; pending?: boolean } | null) => {
        if (cancelled || !data) return;
        if (data.line) setLine(data.line);
        else if (!data.pending) setLine("");
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [bots]);
  return line;
}
