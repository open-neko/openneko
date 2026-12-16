"use client";

import { createContext, createElement, useCallback, useContext, useEffect, useState } from "react";
import { usePathname } from "next/navigation";
import type { BotSummary, GroupChat } from "@/lib/bots";
import { onPersonEvent } from "@/lib/person-events";

type BotsState = { bots: BotSummary[] | null; groups: GroupChat[]; failed: boolean };

type BotsContextValue = BotsState & {
  reload: () => void;
  markSeen: (threadId: string) => void;
  markRunning: (threadId: string) => void;
};

const BotsContext = createContext<BotsContextValue>({
  bots: null,
  groups: [],
  failed: false,
  reload: () => {},
  markSeen: () => {},
  markRunning: () => {},
});

export function BotsProvider({ children }: { children: React.ReactNode }) {
  const pathname = usePathname();
  const [state, setState] = useState<BotsState>({ bots: null, groups: [], failed: false });
  const [version, setVersion] = useState(0);

  useEffect(() => {
    let cancelled = false;
    const groups = fetch("/api/v1/group-chats")
      .then((res) => (res.ok ? res.json() : null))
      .then((data: { groups?: GroupChat[] } | null) => data?.groups ?? null)
      .catch(() => null);
    fetch("/api/v1/bots")
      .then((res) => (res.ok ? res.json() : Promise.reject(res)))
      .then(async (data: { bots?: BotSummary[] }) => {
        const loaded = await groups;
        if (!cancelled) setState((prev) => ({ bots: data.bots ?? [], groups: loaded ?? prev.groups, failed: false }));
      })
      .catch(() => {
        if (!cancelled) setState((prev) => (prev.bots ? prev : { bots: null, groups: [], failed: true }));
      });
    return () => {
      cancelled = true;
    };
  }, [pathname, version]);

  // The server tells this client when a bot, a chat or a run changes.
  useEffect(() => {
    let timer: number | null = null;
    const refresh = () => {
      if (timer !== null) return;
      timer = window.setTimeout(() => {
        timer = null;
        setVersion((v) => v + 1);
      }, 150);
    };
    const stop = onPersonEvent((event) => {
      if (event.type !== "computer") refresh();
    });
    return () => {
      stop();
      if (timer !== null) window.clearTimeout(timer);
    };
  }, []);

  const reload = useCallback(() => setVersion((v) => v + 1), []);
  const markSeen = useCallback((threadId: string) => {
    setState((prev) =>
      prev.bots?.some((b) => b.threadId === threadId && b.unread)
        ? { ...prev, bots: prev.bots.map((b) => (b.threadId === threadId ? { ...b, unread: false } : b)) }
        : prev,
    );
    void fetch(`/api/v1/bots/thread/${threadId}/seen`, { method: "POST" }).catch(() => {});
  }, []);
  // The open chat started a run: show it in the list before the next refresh.
  const markRunning = useCallback((threadId: string) => {
    setState((prev) =>
      prev.bots?.some((b) => b.threadId === threadId && !b.running)
        ? { ...prev, bots: prev.bots.map((b) => (b.threadId === threadId ? { ...b, running: true } : b)) }
        : prev,
    );
  }, []);
  return createElement(BotsContext.Provider, { value: { ...state, reload, markSeen, markRunning } }, children);
}

export function useBots() {
  return useContext(BotsContext);
}
