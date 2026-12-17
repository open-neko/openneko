"use client";

import { useCallback, useEffect, useState } from "react";
import type { BotMemory, BotRoutine, BotRule, BotSchedule, BotSummary, BotWatch } from "@/lib/bots";
import { onPersonEvent } from "@/lib/person-events";

export type BotDetail = {
  bot: BotSummary;
  routines: BotRoutine[];
  rules?: BotRule[];
  watches?: BotWatch[];
  schedules?: BotSchedule[];
  memories?: BotMemory[];
};

/** One bot with its routines, and the switch that pauses or resumes a routine. */
export function useBotDetail(botId: string) {
  const [detail, setDetail] = useState<BotDetail | null>(null);
  const [failed, setFailed] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [version, setVersion] = useState(0);

  useEffect(() => {
    let cancelled = false;
    fetch(`/api/v1/bots/${botId}`)
      .then((res) => (res.ok ? res.json() : Promise.reject(res)))
      .then((data: BotDetail) => {
        if (!cancelled) setDetail(data);
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, [botId, version]);

  useEffect(
    () =>
      onPersonEvent((event) => {
        if (event.type === "bots" || event.type === "resync") setVersion((n) => n + 1);
      }),
    [],
  );

  const setEnabled = useCallback(
    async (kind: "routines" | "schedules", id: string, enabled: boolean) => {
      setBusy(id);
      try {
        const res = await fetch(`/api/v1/bots/${botId}/${kind}/${id}`, {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ enabled }),
        });
        if (!res.ok) return;
        setDetail((prev) => {
          if (!prev) return prev;
          return kind === "routines"
            ? { ...prev, routines: prev.routines.map((r) => (r.id === id ? { ...r, enabled } : r)) }
            : { ...prev, schedules: (prev.schedules ?? []).map((s) => (s.id === id ? { ...s, enabled } : s)) };
        });
      } finally {
        setBusy(null);
      }
    },
    [botId],
  );

  return { detail, setDetail, failed, busy, setEnabled };
}
