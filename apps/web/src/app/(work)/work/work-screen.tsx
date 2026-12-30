"use client";

import { takeSendOnOpen } from "@/lib/voice/spoken-send";
import { browserZone } from "@/lib/daypart";
import { acknowledgeWorkStartup } from "@/lib/work-startup-timing";
import { onPersonEvent } from "@/lib/person-events";

import "@/a2ui/components";
import {
  ChevronsDownUp,
  ChevronsUpDown,
  Clock,
  History,
  Plus,
  Printer,
} from "lucide-react";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  useParams,
  usePathname,
  useRouter,
  useSearchParams,
} from "next/navigation";
import BriefingCard from "@/components/BriefingCard";
import { Card } from "@/components/ui/card";
import WorkHistoryDrawer from "@/components/WorkHistoryDrawer";
import BotGreeting from "@/components/chat/BotGreeting";
import { useThreadBot } from "@/components/chat/useThreadBot";
import { useBots } from "@/components/chat/useBots";
import { ThreadJump } from "@/components/chat/ThreadJump";
import { BotAvatar } from "@/components/chat/BotAvatar";
import { botStateForRun, useSetBotMood } from "@/components/chat/bot-mood";
import type { NekoState } from "@neko/avatars";
import { CHAT_PAGE_RUNS, cachedThread, fetchThreadPage, rememberThread } from "@/lib/thread-cache";
import { parseBriefingCardMessage } from "@/lib/briefing-card-context";
import {
  activeWorkMentions,
  appendWorkMentionBlock,
  stripWorkMentionBlock,
  type WorkMention,
} from "@/lib/workflow-mention";
import { namedMembers } from "@/lib/bots";
import { SkeletonList } from "@/components/ui/skeleton";
import { EmptyState } from "@/components/ui/empty";
import { printThread } from "@/lib/print-thread";
import { confirmSessionUser, useSession } from "@/lib/session-client";
import { Button } from "@/components/ui/button";
import { LocalDateTime } from "@/components/ui/local-date-time";
import { parseClarificationReply } from "@/a2ui/action";
import {
  isBrowserOnline,
  reportNetworkOffline,
  reportNetworkOnline,
  useOnlineStatus,
} from "@/spa/pwa";
import { useWorkShell } from "../work-shell-context";
import { joinMessageWithAttachments, uploadFiles } from "./work-attachments";
import { WorkComposer, useWorkMentions } from "./work-composer";
import { DayChip, sameLocalDay } from "./work-day-chip";
import { EmptyAsk, MessageBubble, PendingMemoryPanel } from "./work-messages";
import { OfflineFailedElsewhere, OfflineLossNotice, WorkFailureNotice } from "./work-notices";
import {
  cancelOfflineQuestion,
  claimNextOfflineQuestion,
  completeOfflineQuestion,
  deferAfterNetworkFailure,
  dismissOfflineQueueLosses,
  enqueueOfflineQuestion,
  hasSendableOfflineQuestion,
  moveNewChatQuestions,
  offlineQueueUser,
  offlineSendOutcome,
  newClientRequestId,
  OFFLINE_SEND_TIMEOUT_MS,
  requeueOfflineQuestion,
  retryOfflineQuestion,
  settleOfflineRefusal,
  setOfflineQueueUser,
  useOfflineQueue,
  useOfflineQueueLosses,
  useOfflineStorageBroken,
  withOfflineQueueLock,
  queuedMessage,
  type QueuedQuestion,
} from "./work-offline-queue";
import { Tooltip } from "@/components/ui/tooltip";
import { followRunEvents } from "./work-run-events";
import { RunTimeline } from "./work-run-timeline";
import {
  applyStreamEventToBundle,
  isRunInFlight,
  latestInFlightRun,
  prependOlder,
  runWasCancelled,
  withAssistantTimelinePlaceholders,
} from "./work-thread";
import { isSavedMessage, quoteOf, serviceAuthor, withReaction, withReactionsOf } from "./work-reply";
import { seenMessageId } from "./work-seen";
import type {
  ActiveRunStream,
  MessageQuote,
  MessageRecord,
  PendingMemory,
  RunRecord,
  ThreadBundle,
  UploadedWorkFile,
  WorkEvent,
} from "./work-types";
import { copyText } from "@/lib/copy-text";
import { withRunEventFormat } from "@/lib/run-event-format";

const REASONING_STORAGE_KEY = "openneko.work.reasoning";

const RUN_IN_FLIGHT_RETRIES = 5;

class ThreadCreateRefused extends Error {
  constructor(
    readonly res: { status: number; headers: Headers; code?: string },
    message: string,
  ) {
    super(message);
  }
}

const ONLINE_RETRY_MAX_MS = 30_000;
const VERSION_POLL_MAX_MS = 30_000;

function sendTimeout(): AbortSignal | undefined {
  return typeof AbortSignal !== "undefined" && "timeout" in AbortSignal
    ? AbortSignal.timeout(OFFLINE_SEND_TIMEOUT_MS)
    : undefined;
}

async function refusalBody(res: Response): Promise<{ error?: string; code?: string }> {
  return (await res.json().catch(() => ({}))) as { error?: string; code?: string };
}

export default function WorkScreen() {
  const router = useRouter();
  const params = useParams();
  const searchParams = useSearchParams();
  const threadBase = usePathname()?.startsWith("/chat/") ? "/chat/t" : "/work";
  const inBotChat = threadBase !== "/work";
  const routeThreadId =
    typeof params?.threadId === "string" ? params.threadId : null;
  const { bot: threadBot } = useThreadBot(routeThreadId, inBotChat);
  const { bots: listedBots, groups, markSeen, reload: reloadBots } = useBots();
  const group = (inBotChat && groups.find((g) => g.threadId === routeThreadId)) || null;
  const groupBots = useMemo(
    () =>
      group
        ? group.members.map((m): WorkMention => ({ kind: "bot", id: m.id, name: m.name, description: "Bot of this group" }))
        : null,
    [group],
  );
  const assistantName = group?.name ?? threadBot?.name ?? "OpenNeko";
  const {
    setActiveRunId,
    insertComposerRef,
    submitFollowUpRef,
  } = useWorkShell();
  const [gateChecked, setGateChecked] = useState(false);
  const [gateError, setGateError] = useState<string | null>(null);
  const [activeThreadId, setActiveThreadId] = useState<string | null>(null);
  const [bundle, setBundle] = useState<ThreadBundle | null>(null);
  const [pendingMemories, setPendingMemories] = useState<PendingMemory[]>([]);
  const [draft, setDraft] = useState(() => searchParams?.get("seed") ?? "");
  const [files, setFiles] = useState<File[]>([]);
  const [loadingThread, setLoadingThread] = useState(false);
  const routeThreadIdRef = useRef(routeThreadId);
  routeThreadIdRef.current = routeThreadId;
  const [loadingOlder, setLoadingOlder] = useState(false);
  const olderSentinelRef = useRef<HTMLDivElement | null>(null);
  const keepOffsetRef = useRef<number | null>(null);
  const loadOlderRef = useRef<() => Promise<boolean>>(async () => false);
  const [sending, setSending] = useState(false);
  const [streamError, setStreamError] = useState<string | null>(null);
  const [activeRunId, setActiveRunIdState] = useState<string | null>(null);
  const [historyOpen, setHistoryOpen] = useState(false);
  const endRef = useRef<HTMLDivElement | null>(null);
  const transcriptRef = useRef<HTMLDivElement | null>(null);
  const [reasoningExpanded, setReasoningExpanded] = useState(false);
  useEffect(() => {
    // Read after hydration so the server and first client render agree.
    const id = window.setTimeout(() => {
      try {
        setReasoningExpanded(window.localStorage.getItem(REASONING_STORAGE_KEY) === "expanded");
      } catch {
        // Storage can be unavailable; reasoning then starts collapsed.
      }
    }, 0);
    return () => window.clearTimeout(id);
  }, []);
  const toggleReasoning = () => {
    setReasoningExpanded((expanded) => {
      try {
        window.localStorage.setItem(REASONING_STORAGE_KEY, expanded ? "collapsed" : "expanded");
      } catch {
        // The choice still applies to this page.
      }
      return !expanded;
    });
  };
  const [reply, setReply] = useState<{ threadId: string | null; quote: MessageQuote } | null>(null);
  const replyQuote = reply && reply.threadId === routeThreadId ? reply.quote : null;
  const setReplyQuote = (quote: MessageQuote | null) => setReply(quote ? { threadId: routeThreadId, quote } : null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const mentions = useWorkMentions(draft, setDraft, textareaRef, groupBots);
  const { setMention, draftMentions, setDraftMentions } = mentions;
  const activeRunStreamRef = useRef<ActiveRunStream | null>(null);
  const activeThreadIdRef = useRef<string | null>(null);
  const mountedRef = useRef(true);
  const flushingOfflineRef = useRef(false);
  const sendingClaimedRef = useRef(false);
  const isOnline = useOnlineStatus();
  const offlineQueue = useOfflineQueue();
  const storageBroken = useOfflineStorageBroken();
  const offlineLosses = useOfflineQueueLosses();
  const session = useSession();
  const sessionKnown = session !== undefined;
  const sessionUserId = session?.user?.id ?? null;
  useEffect(() => {
    if (sessionKnown) setOfflineQueueUser(sessionUserId);
  }, [sessionKnown, sessionUserId]);
  const sendingRef = useRef(false);
  sendingRef.current = sending;
  const currentThreadKey = activeThreadId ?? routeThreadId ?? null;
  const queuedQuestions = useMemo(
    () =>
      offlineQueue.filter(
        (item) =>
          item.status !== "sending" &&
          item.threadBase === threadBase &&
          item.threadId === currentThreadKey,
      ),
    [offlineQueue, threadBase, currentThreadKey],
  );
  const failedElsewhere = useMemo(
    () =>
      offlineQueue.filter(
        (item) =>
          item.status === "failed" &&
          !(item.threadBase === threadBase && item.threadId === currentThreadKey),
      ),
    [offlineQueue, threadBase, currentThreadKey],
  );
  const waitingQuestions = useMemo(
    () => queuedQuestions.filter((item) => item.status === "waiting"),
    [queuedQuestions],
  );
  const allWaiting = useMemo(
    () => offlineQueue.filter((item) => item.status === "waiting"),
    [offlineQueue],
  );
  const [retryTick, setRetryTick] = useState(0);
  useEffect(() => {
    const now = Date.now();
    const next = Math.min(
      ...allWaiting.map((item) => item.retryAt ?? 0).filter((at) => at > now),
    );
    if (!Number.isFinite(next)) return;
    const timer = window.setTimeout(() => setRetryTick((n) => n + 1), next - now + 50);
    return () => window.clearTimeout(timer);
  }, [allWaiting]);

  const endOfflineFlush = () => {
    flushingOfflineRef.current = false;
    if (!mountedRef.current) return;
    const openThread = activeThreadIdRef.current ?? routeThreadIdRef.current;
    const sendable = hasSendableOfflineQuestion(
      (item) =>
        !(item.threadBase === threadBase && item.threadId === openThread) || !sendingRef.current,
    );
    if (sendable) setRetryTick((n) => n + 1);
  };

  const updateActiveRunId = (next: string | null) => {
    setActiveRunIdState(next);
    setActiveRunId(next);
  };

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      activeRunStreamRef.current?.close();
      activeRunStreamRef.current = null;
      setActiveRunId(null);
    };
    // setActiveRunId comes from a stable provider; intentional empty deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    activeThreadIdRef.current = activeThreadId;
  }, [activeThreadId]);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const res = await fetch("/api/v1/onboarding/status", { cache: "no-store" });
        const status = await res.json().catch(() => ({ state: "db_error", message: "Could not reach server" }));
        if (cancelled) return;
        reportNetworkOnline();
        if (status.state === "db_error") {
          setGateError(status.message ?? "Database unavailable");
          setGateChecked(true);
          return;
        }
        if (
          status.state === "needs_wizard" ||
          status.state === "needs_persona"
        ) {
          router.replace("/onboarding");
          return;
        }
        if (status.state === "failed") {
          router.replace("/onboarding?failed=1");
          return;
        }
        if (status.state === "processing") {
          router.replace("/business-profile?from=setup");
          return;
        }
        setGateChecked(true);
      } catch {
        if (cancelled) return;
        reportNetworkOffline();
        setGateChecked(true);
      }
    })();
    return () => { cancelled = true; };
  }, [router]);

  // React to URL thread changes. The /work page (no threadId) is the new-thread
  // state: clear the screen and let the composer create a thread on first send.
  useEffect(() => {
    if (!gateChecked || gateError) return;
    if (routeThreadId) {
      if (routeThreadId !== activeThreadIdRef.current) {
        void loadThread(routeThreadId);
      }
      return;
    }
    void resolveLandingThread();
    // loadThread/resolveLandingThread are stable closures over component state.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [gateChecked, gateError, routeThreadId]);

  // A bot chat in front of the reader is a read chat: clear its marker in the chat list.
  const threadUnread = listedBots?.some((b) => b.threadId === activeThreadId && b.unread) ?? false;
  useEffect(() => {
    if (!inBotChat || !activeThreadId || !bundle || !threadUnread) return;
    const threadId = activeThreadId;
    const seen = () => {
      if (document.visibilityState === "visible" && document.hasFocus()) markSeen(threadId);
    };
    seen();
    window.addEventListener("focus", seen);
    return () => window.removeEventListener("focus", seen);
  }, [inBotChat, activeThreadId, bundle, markSeen, threadUnread]);

  // A routine or another bot can reply in a chat while it is open. The
  // server tells this client about each new run, and the run then streams.
  const latestRunRef = useRef<{ id: string; status: string } | null>(null);
  useEffect(() => {
    const last = bundle?.runs[bundle.runs.length - 1];
    latestRunRef.current = last ? { id: last.id, status: last.status } : null;
  }, [bundle]);
  useEffect(() => {
    if (!inBotChat || !routeThreadId) return;
    const threadId = routeThreadId;
    let busy = false;
    const refresh = async () => {
      // The send of this client follows its own run.
      if (busy || document.visibilityState !== "visible" || activeRunStreamRef.current || sendingRef.current) return;
      busy = true;
      try {
        const data = await fetchThreadPage<ThreadBundle>(threadId);
        if (!data || routeThreadIdRef.current !== threadId || activeRunStreamRef.current || sendingRef.current) return;
        const latest = data.runs[data.runs.length - 1];
        const known = latestRunRef.current;
        if (!latest || (known?.id === latest.id && known.status === latest.status)) {
          setBundle((prev) => (prev ? withReactionsOf(prev, data) : prev));
          return;
        }
        const nextBundle = withAssistantTimelinePlaceholders(data);
        setBundle(nextBundle);
        resumeLatestInFlightRun(threadId, nextBundle);
      } finally {
        busy = false;
      }
    };
    const refreshReactions = async () => {
      const data = await fetchThreadPage<ThreadBundle>(threadId);
      if (data && routeThreadIdRef.current === threadId) {
        setBundle((prev) => (prev ? withReactionsOf(prev, data) : prev));
      }
    };
    const onVisible = () => void refresh();
    document.addEventListener("visibilitychange", onVisible);
    const stop = onPersonEvent((event) => {
      if (event.type === "resync" || ((event.type === "run" || event.type === "message") && event.threadId === threadId)) {
        void refresh();
      } else if (event.type === "reactions" && event.threadId === threadId) {
        void refreshReactions();
      }
    });
    return () => {
      document.removeEventListener("visibilitychange", onVisible);
      stop();
    };
    // resumeLatestInFlightRun is a stable closure over component state.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [inBotChat, routeThreadId]);

  // Follow new output only while the reader is at the bottom of a running
  // thread. Opening a thread, scrolling up, or clicking into the transcript
  // (a tool call, reasoning or text) leaves the page where the reader put it.
  const followRef = useRef(false);
  const ignoreScrollUntilRef = useRef(0);
  useEffect(() => {
    const nearBottom = () =>
      window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 120;
    const onScroll = () => {
      if (Date.now() < ignoreScrollUntilRef.current) return;
      followRef.current = nearBottom();
    };
    const stop = () => {
      followRef.current = false;
      ignoreScrollUntilRef.current = 0;
    };
    const onWheel = (event: WheelEvent) => {
      if (event.deltaY < 0) stop();
    };
    const onPointerDown = (event: PointerEvent) => {
      if (transcriptRef.current?.contains(event.target as Node)) stop();
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("wheel", onWheel, { passive: true });
    window.addEventListener("touchmove", stop, { passive: true });
    document.addEventListener("pointerdown", onPointerDown, true);
    return () => {
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("wheel", onWheel);
      window.removeEventListener("touchmove", stop);
      document.removeEventListener("pointerdown", onPointerDown, true);
    };
  }, []);

  // An Ask thread opens at the top. A bot chat opens at its latest message.
  // Neither is followed until the reader sends.
  useEffect(() => {
    followRef.current = false;
    window.scrollTo({ top: 0 });
  }, [routeThreadId]);

  useEffect(() => {
    const transcript = transcriptRef.current;
    if (!inBotChat || loadingThread || !transcript || !bundle?.messages.length) return;
    const toEnd = () =>
      window.scrollTo({ top: document.documentElement.scrollHeight, behavior: "instant" });
    const resize = new ResizeObserver(toEnd);
    const release = () => resize.disconnect();
    toEnd();
    resize.observe(transcript);
    const timer = window.setTimeout(release, 2000);
    window.addEventListener("wheel", release, { once: true, passive: true });
    window.addEventListener("touchstart", release, { once: true, passive: true });
    return () => {
      window.clearTimeout(timer);
      release();
      window.removeEventListener("wheel", release);
      window.removeEventListener("touchstart", release);
    };
    // Only the end of a thread load moves the reader.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [inBotChat, loadingThread, activeThreadId]);

  useEffect(() => {
    if (inBotChat && activeThreadId && bundle && !loadingThread) rememberThread(activeThreadId, bundle);
  }, [inBotChat, activeThreadId, bundle, loadingThread]);

  useLayoutEffect(() => {
    if (keepOffsetRef.current === null) return;
    window.scrollTo({ top: document.documentElement.scrollHeight - keepOffsetRef.current, behavior: "instant" });
    keepOffsetRef.current = null;
  }, [bundle]);

  useEffect(() => {
    loadOlderRef.current = loadOlder;
  });

  useEffect(() => {
    let lastY = window.scrollY;
    const onScroll = () => {
      const up = window.scrollY < lastY;
      lastY = window.scrollY;
      const top = olderSentinelRef.current?.getBoundingClientRect().bottom;
      if (up && top !== undefined && top > -800) void loadOlderRef.current();
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, []);

  // Sending shows the question and the running indicator, then follows.
  useEffect(() => {
    if (!sending) return;
    followRef.current = true;
    ignoreScrollUntilRef.current = Date.now() + 800;
    endRef.current?.scrollIntoView({ behavior: "smooth", block: "end" });
  }, [sending]);

  useEffect(() => {
    if ((sending || activeRunId) && followRef.current) endRef.current?.scrollIntoView({ block: "end" });
  }, [bundle, sending, activeRunId]);

  // Register the handle the rail's "Ask next" chips call to drop a question
  // into the composer (focused, caret at end) so the operator can edit it
  // before sending — it never fires on its own. setDraft runs from the click,
  // not synchronously inside this effect.
  useEffect(() => {
    insertComposerRef.current = (q: string) => {
      setDraft(q);
      setDraftMentions([]);
      setMention(null);
      requestAnimationFrame(() => {
        const ta = textareaRef.current;
        if (ta) {
          ta.focus();
          ta.setSelectionRange(ta.value.length, ta.value.length);
        }
      });
    };
    return () => {
      insertComposerRef.current = null;
    };
  }, [insertComposerRef, setDraftMentions, setMention]);

  // Register the handle an interactive A2UI Choice calls to submit a follow-up
  // turn. Re-registered each render so the closure sees the latest thread/state.
  useEffect(() => {
    submitFollowUpRef.current = (prompt: string) => {
      void sendText(prompt);
    };
    return () => {
      submitFollowUpRef.current = null;
    };
  });

  // Auto-grow the textarea up to its max-height (~9 lines); past that the
  // textarea scrolls internally. CSS alone can't do this — `rows={1}` is
  // the floor and there's no `content-size` for textareas. Keep the cap in
  // sync with .work-input { max-height } in globals.css.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 222)}px`;
  }, [draft]);

  function resolveLandingThread() {
    activeThreadIdRef.current = null;
    setActiveThreadId(null);
    activeRunStreamRef.current?.close();
    activeRunStreamRef.current = null;
    setSending(false);
    updateActiveRunId(null);
    setBundle(null);
    setPendingMemories([]);
  }

  async function loadThread(threadId: string) {
    // A bot chat opened before shows at once and refreshes in the background.
    const cached = inBotChat ? cachedThread<ThreadBundle>(threadId) : null;
    const alreadyShowingThread =
      activeThreadIdRef.current === threadId && bundle !== null;
    if (cached && !alreadyShowingThread) {
      setBundle(withAssistantTimelinePlaceholders(cached));
      activeThreadIdRef.current = threadId;
      setActiveThreadId(threadId);
    } else if (!alreadyShowingThread) {
      setLoadingThread(true);
    }
    try {
      const data = inBotChat
        ? await fetchThreadPage<ThreadBundle>(threadId)
        : await fetch(withRunEventFormat(`/api/v1/work/threads/${threadId}`), {
            cache: "no-store",
          })
            .then((res) => (res.ok ? (res.json() as Promise<ThreadBundle>) : null))
            .catch(() => null);
      if (routeThreadIdRef.current && routeThreadIdRef.current !== threadId) return;
      if (!data) {
        if (typeof navigator !== "undefined" && navigator.onLine === false) {
          reportNetworkOffline();
        }
        if (cached || alreadyShowingThread) return;
        activeRunStreamRef.current?.close();
        activeRunStreamRef.current = null;
        setSending(false);
        updateActiveRunId(null);
        setBundle(null);
        return;
      }
      reportNetworkOnline();
      const nextBundle = withAssistantTimelinePlaceholders(data);
      setBundle(nextBundle);
      activeThreadIdRef.current = threadId;
      setActiveThreadId(threadId);
      resumeLatestInFlightRun(threadId, nextBundle);
      await loadPendingMemories(threadId);
    } finally {
      setLoadingThread(false);
    }
  }

  async function loadOlder(): Promise<boolean> {
    const threadId = activeThreadIdRef.current;
    const before = bundle?.runs[0]?.id;
    if (!threadId || !before || !bundle?.hasOlder || loadingOlder) return false;
    setLoadingOlder(true);
    try {
      const res = await fetch(
        withRunEventFormat(`/api/v1/work/threads/${threadId}?limit=${CHAT_PAGE_RUNS}&before=${encodeURIComponent(before)}`),
        { cache: "no-store" },
      );
      if (!res.ok || activeThreadIdRef.current !== threadId) return false;
      const older = withAssistantTimelinePlaceholders((await res.json()) as ThreadBundle);
      keepOffsetRef.current = document.documentElement.scrollHeight - window.scrollY;
      setBundle((prev) => (prev ? prependOlder(prev, older) : prev));
      return Boolean(older.hasOlder);
    } finally {
      setLoadingOlder(false);
    }
  }

  async function loadAllOlder() {
    const threadId = activeThreadIdRef.current;
    if (!threadId || !bundle?.hasOlder) return;
    const res = await fetch(withRunEventFormat(`/api/v1/work/threads/${threadId}`), {
      cache: "no-store",
    });
    if (!res.ok || activeThreadIdRef.current !== threadId) return;
    const full = withAssistantTimelinePlaceholders((await res.json()) as ThreadBundle);
    setBundle((prev) => (prev ? prependOlder(prev, { ...full, hasOlder: false }) : prev));
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  }

  async function loadPendingMemories(threadId: string) {
    try {
      const res = await fetch(
        `/api/v1/work/memories/pending?threadId=${encodeURIComponent(threadId)}`,
        { cache: "no-store" },
      );
      if (!res.ok) return;
      const data = (await res.json()) as { pending: PendingMemory[] };
      setPendingMemories(data.pending ?? []);
    } catch {
      // Ignore pending memory load failures while offline.
    }
  }

  async function createThread(
    clientRequestId?: string,
    expectedUserId: string | null = sessionUserId,
    signal?: AbortSignal,
  ): Promise<string> {
    const res = await fetch("/api/v1/work/threads", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      ...(signal ? { signal } : {}),
      body: JSON.stringify({
        ...(clientRequestId ? { clientRequestId } : {}),
        ...(expectedUserId ? { expectedUserId } : {}),
      }),
    });
    if (!res.ok) {
      const errBody = await refusalBody(res);
      throw new ThreadCreateRefused(
        { status: res.status, headers: res.headers, code: errBody.code },
        errBody.error ?? `HTTP ${res.status}`,
      );
    }
    const data = (await res.json()) as {
      thread: {
        id: string;
        title: string;
        createdAt: string;
        updatedAt: string;
        lastMessageAt: string;
      };
    };
    const nextId = data.thread.id;
    activeThreadIdRef.current = nextId;
    setActiveThreadId(nextId);
    setBundle({
      thread: data.thread,
      runs: [],
      messages: [],
      eventsByRun: {},
    });
    setPendingMemories([]);
    router.replace(`${threadBase}/${nextId}`);
    return nextId;
  }

  function queueQuestionOffline(
    content: string,
    targetThreadId: string | null,
    clientRequestId?: string,
    replyTo: MessageQuote | null = null,
  ) {
    reportNetworkOffline();
    enqueueOfflineQuestion({
      id: clientRequestId,
      threadId: targetThreadId,
      threadBase,
      content,
      replyTo,
    });
    setReplyQuote(null);
    setDraft("");
    setFiles([]);
    setDraftMentions([]);
    setMention(null);
    followRef.current = true;
    ignoreScrollUntilRef.current = Date.now() + 800;
    requestAnimationFrame(() => {
      endRef.current?.scrollIntoView({ behavior: "smooth", block: "end" });
    });
  }

  // The bot works on an earlier message. The server keeps this one, each
  // device shows it as waiting, and the bot takes it when it is free.
  async function sendToBusyBot(threadId: string, message: string, replyTo: MessageQuote | null) {
    const tempId = `temp-${Date.now()}`;
    setBundle((prev) =>
      prev
        ? {
            ...prev,
            messages: [
              ...prev.messages,
              { id: tempId, runId: null, role: "user", content: message, createdAt: new Date().toISOString(), replyTo, waiting: true },
            ],
          }
        : prev,
    );
    setReplyQuote(null);
    setDraft("");
    setDraftMentions([]);
    setMention(null);
    setStreamError(null);
    const res = await fetch(`/api/v1/work/threads/${threadId}/runs`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        message,
        ...browserZone(),
        clientRequestId: newClientRequestId(),
        ...(replyTo ? { replyTo: replyTo.id } : {}),
        ...(sessionUserId ? { expectedUserId: sessionUserId } : {}),
      }),
    }).catch(() => null);
    if (!res?.ok) {
      setBundle((prev) => (prev ? { ...prev, messages: prev.messages.filter((m) => m.id !== tempId) } : prev));
      setDraft(message);
      setStreamError("The message was not sent. Try again.");
      return;
    }
    const data = (await res.json()) as { waiting?: boolean; messageId?: string };
    if (!mountedRef.current || activeThreadIdRef.current !== threadId) return;
    if (data.waiting && data.messageId) {
      const id = data.messageId;
      setBundle((prev) =>
        prev ? { ...prev, messages: prev.messages.map((m) => (m.id === tempId ? { ...m, id } : m)) } : prev,
      );
      return;
    }
    await loadThread(threadId);
  }

  async function sendMessage() {
    const submittedAt = performance.now();
    const trimmed = draft.trim();
    if (!trimmed && files.length === 0) return;

    const selectedMentions = activeWorkMentions(draft, draftMentions);
    const initialThreadId = activeThreadId ?? routeThreadId ?? null;
    if (sending && isBrowserOnline() && threadBot && !group && files.length === 0 && initialThreadId && trimmed) {
      await sendToBusyBot(initialThreadId, appendWorkMentionBlock(trimmed, selectedMentions), replyQuote);
      return;
    }
    if (sending && (isBrowserOnline() || files.length > 0)) return;

    // In a group chat a message that names no bot is a note: no bot answers it.
    if (group && namedMembers(trimmed, group.members).length === 0) {
      if (files.length > 0) {
        setStreamError("Name a bot with @ and its name to send a file.");
        return;
      }
      setStreamError(null);
      const res = await fetch(`/api/v1/group-chats/${group.threadId}/messages`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ message: trimmed, ...(replyQuote ? { replyTo: replyQuote.id } : {}) }),
      }).catch(() => null);
      if (!res?.ok) {
        setStreamError("The message was not sent. Try again.");
        return;
      }
      setReplyQuote(null);
      setDraft("");
      setDraftMentions([]);
      setMention(null);
      await loadThread(group.threadId);
      reloadBots();
      return;
    }

    if (!isBrowserOnline() && files.length === 0) {
      const offlineMessage = appendWorkMentionBlock(trimmed, selectedMentions);
      queueQuestionOffline(offlineMessage, initialThreadId, undefined, replyQuote);
      return;
    }

    setSending(true);
    setStreamError(null);

    let threadId = initialThreadId;
    if (!threadId) {
      try {
        threadId = await createThread();
      } catch {
        setSending(false);
        if (files.length === 0) {
          queueQuestionOffline(
            appendWorkMentionBlock(trimmed, selectedMentions),
            null,
          );
        } else {
          reportNetworkOffline();
        }
        return;
      }
    }

    let uploads: UploadedWorkFile[] = [];
    if (threadId && files.length > 0) {
      const result = await uploadFiles(threadId, files);
      uploads = result.uploaded;
      if (result.errors.length > 0) {
        setStreamError(result.errors.join(" · "));
      }
      if (uploads.length === 0 && result.errors.length > 0) {
        setSending(false);
        return;
      }
    }
    const message = appendWorkMentionBlock(
      joinMessageWithAttachments(trimmed, uploads),
      selectedMentions,
    );
    const tempMessageId = `temp-${Date.now()}`;
    const replyTo = replyQuote;
    const tempMessage: MessageRecord = {
      id: tempMessageId,
      runId: null,
      role: "user",
      content: message,
      createdAt: new Date().toISOString(),
      replyTo,
    };
    setBundle((prev) =>
      prev
        ? { ...prev, messages: [...prev.messages, tempMessage] }
        : prev,
    );
    setReplyQuote(null);
    setDraft("");
    setFiles([]);
    setDraftMentions([]);
    setMention(null);

    const clientRequestId = newClientRequestId();
    const dispatched = await postAndStreamRun(
      threadId,
      message,
      submittedAt,
      tempMessageId,
      { clientRequestId, replyTo },
    );
    if (!dispatched) {
      queueQuestionOffline(message, threadId, clientRequestId, replyTo);
    }
  }

  const openThreadId = bundle ? activeThreadId : null;
  useEffect(() => {
    if (!openThreadId) return;
    const timer = window.setTimeout(() => {
      if (takeSendOnOpen(openThreadId)) void sendMessage();
    });
    return () => window.clearTimeout(timer);
    // Only the chat that opens matters; the draft is already its text.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [openThreadId]);

  // Sends the answer of a form or a card button. The chat shows no bubble
  // for it.
  async function sendText(text: string) {
    const trimmed = text.trim();
    if (!trimmed || sending) return;
    const initialThreadId = activeThreadId ?? routeThreadId ?? null;
    if (!isBrowserOnline()) {
      setStreamError("You are offline. Press it again when you are back online.");
      return;
    }
    setSending(true);
    setStreamError(null);
    let threadId = initialThreadId;
    if (!threadId) {
      try {
        threadId = await createThread();
      } catch {
        setSending(false);
        setStreamError("The answer was not sent. Press it again.");
        return;
      }
    }
    if (!threadId) {
      setSending(false);
      return;
    }
    const tempMessageId = `temp-${Date.now()}`;
    const tempMessage: MessageRecord = {
      id: tempMessageId,
      runId: null,
      role: "user",
      content: trimmed,
      createdAt: new Date().toISOString(),
      fromForm: true,
    };
    setBundle((prev) =>
      prev ? { ...prev, messages: [...prev.messages, tempMessage] } : prev,
    );
    const clientRequestId = newClientRequestId();
    const dispatched = await postAndStreamRun(
      threadId,
      trimmed,
      performance.now(),
      tempMessageId,
      { clientRequestId, fromForm: true },
    );
    if (!dispatched) {
      setStreamError("The answer was not sent. Press it again.");
    }
  }

  async function sendClaimedQuestion(
    claimed: QueuedQuestion,
    releaseLock: () => void,
    queueUser: string,
  ) {
    sendingClaimedRef.current = true;
    let threadId = claimed.threadId;
    let tempMessageId: string | null = null;
    try {
      await Promise.resolve();
      if (!mountedRef.current) {
        requeueOfflineQuestion(claimed);
        return;
      }
      setSending(true);
      setStreamError(null);
      threadId = threadId ?? activeThreadIdRef.current ?? routeThreadIdRef.current;
      if (threadId && !bundle) {
        await loadThread(threadId);
      }
      if (!threadId) {
        try {
          threadId = await createThread(claimed.id, queueUser, sendTimeout());
          moveNewChatQuestions(claimed.threadBase, threadId);
        } catch (err) {
          if (!(err instanceof ThreadCreateRefused)) throw err;
          reportNetworkOnline();
          if (settleOfflineRefusal(claimed.id, err.res, err.message) === "signin") {
            void confirmSessionUser();
          }
          setSending(false);
          setStreamError(err.message);
          return;
        }
      }
      tempMessageId = `temp-${Date.now()}`;
      const now = new Date().toISOString();
      const tempMessage = queuedMessage(claimed, tempMessageId);
      const bundleThreadId = threadId;
      setBundle((prev) =>
        prev
          ? { ...prev, messages: [...prev.messages, tempMessage] }
          : {
              thread: {
                id: bundleThreadId,
                title: "",
                createdAt: now,
                updatedAt: now,
                lastMessageAt: now,
              },
              runs: [],
              messages: [tempMessage],
              eventsByRun: {},
            },
      );
      const dispatched = await postAndStreamRun(
        threadId,
        claimed.content,
        performance.now(),
        tempMessageId,
        { clientRequestId: claimed.id, claimed: true, onPosted: releaseLock, expectedUserId: queueUser, replyTo: claimed.replyTo },
      );
      if (!dispatched) {
        deferAfterNetworkFailure(claimed.id, threadId);
      }
    } catch {
      if (tempMessageId) {
        const removeId = tempMessageId;
        setBundle((prev) =>
          prev
            ? {
                ...prev,
                messages: prev.messages.filter((m) => m.id !== removeId),
              }
            : prev,
        );
      }
      setSending(false);
      reportNetworkOffline();
      deferAfterNetworkFailure(claimed.id, threadId);
    } finally {
      releaseLock();
      sendingClaimedRef.current = false;
      endOfflineFlush();
    }
  }

  async function sendQueuedInBackground(claimed: QueuedQuestion, queueUser: string): Promise<boolean> {
    let threadId = claimed.threadId;
    try {
      if (!threadId) {
        const res = await fetch("/api/v1/work/threads", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          signal: sendTimeout(),
          body: JSON.stringify({ clientRequestId: claimed.id, expectedUserId: queueUser }),
        });
        reportNetworkOnline();
        if (!res.ok) {
          const refusal = await refusalBody(res);
          const outcome = settleOfflineRefusal(
            claimed.id,
            { status: res.status, headers: res.headers, code: refusal.code },
            refusal.error ?? `HTTP ${res.status}`,
          );
          if (outcome === "signin") void confirmSessionUser();
          return true;
        }
        const data = (await res.json()) as { thread: { id: string } };
        threadId = data.thread.id;
        moveNewChatQuestions(claimed.threadBase, threadId);
      }
      const res = await fetch(`/api/v1/work/threads/${threadId}/runs`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        signal: sendTimeout(),
        body: JSON.stringify({
          message: claimed.content,
          ...browserZone(),
          clientRequestId: claimed.id,
          expectedUserId: queueUser,
          ...(claimed.replyTo ? { replyTo: claimed.replyTo.id } : {}),
        }),
      });
      reportNetworkOnline();
      if (res.ok) {
        completeOfflineQuestion(claimed.id);
        return true;
      }
      const refusal = await refusalBody(res);
      const outcome = settleOfflineRefusal(
        claimed.id,
        { status: res.status, headers: res.headers, code: refusal.code },
        refusal.error ?? `HTTP ${res.status}`,
        threadId,
      );
      if (outcome === "signin") void confirmSessionUser();
      return true;
    } catch {
      deferAfterNetworkFailure(claimed.id, threadId);
      reportNetworkOffline();
      return false;
    }
  }

  // While offline with questions waiting, ask the server with a growing delay
  // whether the network is back.
  useEffect(() => {
    if (allWaiting.length === 0 || isOnline) return;
    let stopped = false;
    let delay = 1000;
    let timer = 0;
    const poll = () => {
      timer = window.setTimeout(async () => {
        if (typeof navigator === "undefined" || navigator.onLine !== false) {
          try {
            const res = await fetch("/api/v1/version", { cache: "no-store" });
            if (res.ok) {
              reportNetworkOnline();
              return;
            }
          } catch {
            // Still offline.
          }
        }
        if (stopped) return;
        delay = Math.min(delay * 2, VERSION_POLL_MAX_MS);
        poll();
      }, delay);
    };
    poll();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [allWaiting.length, isOnline]);

  useEffect(() => {
    if (!gateChecked || gateError || !isOnline) return;
    if (routeThreadId && !bundle && !loadingThread && waitingQuestions.length === 0) {
      void loadThread(routeThreadId);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [gateChecked, gateError, isOnline, routeThreadId, bundle, loadingThread, waitingQuestions.length]);

  // A message waits for the bot and no answer streams here: look for the
  // turn that the server starts for it.
  const hasHeldMessage = Boolean(bundle?.messages.some((m) => m.waiting && !m.id.startsWith("temp-")));
  useEffect(() => {
    const threadId = activeThreadId;
    if (!hasHeldMessage || sending || !threadId || !isOnline) return;
    const timer = window.setInterval(() => void loadThread(threadId), 2000);
    return () => window.clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hasHeldMessage, sending, activeThreadId, isOnline]);

  // A form in the chat reported to the server, which wakes the bot: look
  // for the turn that starts.
  useEffect(() => {
    const threadId = activeThreadId;
    if (!threadId) return;
    let timers: number[] = [];
    const read = () => {
      timers.forEach((timer) => window.clearTimeout(timer));
      timers = [1500, 4000, 8000, 15000, 25000].map((delay) => window.setTimeout(() => void loadThread(threadId), delay));
    };
    window.addEventListener("openneko:chat-changed", read);
    return () => {
      window.removeEventListener("openneko:chat-changed", read);
      timers.forEach((timer) => window.clearTimeout(timer));
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeThreadId]);

  // One loop sends the first question of each thread. A question of the open
  // thread streams here and waits while a run of this view streams; a
  // question of another thread posts in the background.
  useEffect(() => {
    if (
      !gateChecked ||
      gateError ||
      !sessionUserId ||
      !isOnline ||
      flushingOfflineRef.current ||
      allWaiting.length === 0
    ) {
      return;
    }
    flushingOfflineRef.current = true;
    const here = (item: QueuedQuestion) =>
      item.threadBase === threadBase && item.threadId === currentThreadKey;

    void withOfflineQueueLock(async () => {
      if (!mountedRef.current) return;
      const queueUser = offlineQueueUser();
      const confirmedUser = await confirmSessionUser(sendTimeout());
      if (!mountedRef.current) return;
      if (confirmedUser === undefined) {
        reportNetworkOffline();
        return;
      }
      if (!queueUser || confirmedUser !== queueUser) {
        setOfflineQueueUser(confirmedUser);
        return;
      }
      while (mountedRef.current) {
        const claimed = claimNextOfflineQuestion(
          (item) => !here(item) || !sendingRef.current,
        );
        if (!claimed) return;
        if (here(claimed)) {
          let releaseLock = () => {};
          const posted = new Promise<void>((resolve) => {
            releaseLock = resolve;
          });
          void sendClaimedQuestion(claimed, releaseLock, queueUser);
          await posted;
          return;
        }
        if (!(await sendQueuedInBackground(claimed, queueUser))) return;
      }
    }).finally(() => {
      if (!sendingClaimedRef.current) endOfflineFlush();
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    gateChecked,
    gateError,
    sessionUserId,
    isOnline,
    sending,
    allWaiting.length,
    retryTick,
    currentThreadKey,
    threadBase,
  ]);

  function startReply(message: MessageRecord, author: string) {
    setReplyQuote(quoteOf(message, author));
    requestAnimationFrame(() => textareaRef.current?.focus());
  }

  async function openQuote(id: string) {
    const find = () => {
      const wrapper = transcriptRef.current?.querySelector<HTMLElement>(`[data-message-id="${id}"]`);
      const rows = wrapper?.querySelectorAll<HTMLElement>(".work-bubble.is-user, .work-bubble-row.is-bot-message");
      return rows?.length ? rows[rows.length - 1] : wrapper;
    };
    if (!find() && bundle?.hasOlder) await loadAllOlder();
    const target = find();
    if (!target) return;
    const rect = target.getBoundingClientRect();
    const offset = rect.height > window.innerHeight * 0.6 ? 96 : (window.innerHeight - rect.height) / 2;
    const reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    window.scrollTo({ top: window.scrollY + rect.top - offset, behavior: reduce ? "auto" : "smooth" });
    target.classList.add("chat-message-marked");
    window.setTimeout(() => target.classList.remove("chat-message-marked"), 1600);
  }

  async function react(threadId: string, messageId: string, before: string | null, reaction: string | null) {
    setBundle((prev) => (prev ? withReaction(prev, messageId, reaction) : prev));
    const res = await fetch(`/api/v1/work/threads/${threadId}/messages/${messageId}/reaction`, {
      method: reaction ? "PUT" : "DELETE",
      headers: { "Content-Type": "application/json" },
      ...(reaction ? { body: JSON.stringify({ emoji: reaction }) } : {}),
    }).catch(() => null);
    if (res?.ok) return;
    setBundle((prev) => (prev ? withReaction(prev, messageId, before) : prev));
    setStreamError("The reaction was not saved. Try again.");
  }

  async function copyUserMessage(text: string) {
    try {
      await copyText(text);
    } catch {
      // clipboard permission denied or insecure context — silently no-op
    }
  }

  async function retryOrEditUserMessage(
    messageId: string,
    text: string,
    replyTo: MessageQuote | null = null,
  ): Promise<void> {
    if (sending) return;
    if (!activeThreadId || !text.trim()) return;
    const threadId = activeThreadId;
    setSending(true);
    setStreamError(null);
    if (activeRunId) {
      await fetch(`/api/v1/work/runs/${activeRunId}/cancel`, { method: "POST" }).catch(
        () => {},
      );
    }
    const res = await fetch(`/api/v1/work/threads/${threadId}/truncate`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ messageId }),
    });
    if (!res.ok) {
      const err = await res.json().catch(() => ({}));
      setSending(false);
      setStreamError(err.error ?? `Could not truncate (HTTP ${res.status})`);
      return;
    }
    await loadThread(threadId);
    const tempMessageId = `temp-${Date.now()}`;
    setBundle((prev) =>
      prev
        ? {
            ...prev,
            messages: [
              ...prev.messages,
              {
                id: tempMessageId,
                runId: null,
                role: "user",
                content: text,
                createdAt: new Date().toISOString(),
                replyTo,
              },
            ],
          }
        : prev,
    );
    await postAndStreamRun(threadId, text, performance.now(), tempMessageId, replyTo ? { replyTo } : undefined);
  }

  async function postAndStreamRun(
    threadId: string,
    message: string,
    submittedAt = performance.now(),
    tempMessageId?: string,
    request?: {
      clientRequestId?: string;
      claimed?: boolean;
      onPosted?: () => void;
      expectedUserId?: string;
      replyTo?: MessageQuote | null;
      fromForm?: boolean;
    },
  ): Promise<boolean> {
    // Every entry point must expose the live-run controls. Retry/edit reloads
    // the truncated thread first, and that reload clears `sending` when no
    // earlier run remains in flight.
    setSending(true);
    const expectedUserId = request?.expectedUserId ?? sessionUserId;
    const body = JSON.stringify({
      message,
      ...browserZone(),
      ...(request?.clientRequestId ? { clientRequestId: request.clientRequestId } : {}),
      ...(request?.replyTo ? { replyTo: request.replyTo.id } : {}),
      ...(request?.fromForm ? { fromForm: true } : {}),
      ...(expectedUserId ? { expectedUserId } : {}),
    });
    let res: Response;
    let refusal: { error?: string; code?: string } | null = null;
    try {
      for (let attempt = 0; ; attempt++) {
        const signal = request?.claimed ? sendTimeout() : undefined;
        res = await fetch(`/api/v1/work/threads/${threadId}/runs`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          ...(body.length < 60_000 ? { keepalive: true } : {}),
          ...(signal ? { signal } : {}),
          body,
        });
        if (res.ok) break;
        refusal = await refusalBody(res);
        if (
          request?.claimed ||
          refusal.code !== "run_in_flight" ||
          attempt >= RUN_IN_FLIGHT_RETRIES ||
          !mountedRef.current
        ) {
          break;
        }
        const wait = Number(res.headers.get("Retry-After"));
        const first = (Number.isFinite(wait) && wait > 0 ? wait : 2) * 1000;
        await new Promise((resolve) =>
          window.setTimeout(resolve, Math.min(first * 2 ** attempt, ONLINE_RETRY_MAX_MS)),
        );
      }
    } catch {
      if (tempMessageId) {
        setBundle((prev) =>
          prev
            ? {
                ...prev,
                messages: prev.messages.filter((m) => m.id !== tempMessageId),
              }
            : prev,
        );
      }
      setSending(false);
      reportNetworkOffline();
      return false;
    }
    reportNetworkOnline();
    if (!res.ok) {
      const error = refusal?.error ?? `HTTP ${res.status}`;
      const code = refusal?.code;
      if (request?.clientRequestId && !request.claimed && offlineSendOutcome(res.status, code) === "retry") {
        enqueueOfflineQuestion({
          id: request.clientRequestId,
          threadId,
          threadBase,
          content: message,
          replyTo: request.replyTo,
        });
        settleOfflineRefusal(
          request.clientRequestId,
          { status: res.status, headers: res.headers, code },
          error,
          threadId,
        );
        setSending(false);
        await loadThread(threadId);
        return true;
      }
      const outcome = request?.claimed && request.clientRequestId
        ? settleOfflineRefusal(
            request.clientRequestId,
            { status: res.status, headers: res.headers, code },
            error,
            threadId,
          )
        : null;
      if (outcome ? outcome === "signin" : code === "user_mismatch") {
        void confirmSessionUser();
      }
      request?.onPosted?.();
      setSending(false);
      if (outcome !== "retry") setStreamError(error);
      await loadThread(threadId);
      return true;
    }
    if (request?.claimed && request.clientRequestId) {
      completeOfflineQuestion(request.clientRequestId);
    }
    request?.onPosted?.();
    const { runId, actorRole } = (await res.json()) as {
      runId: string;
      actorRole?: RunRecord["actorRole"];
    };
    acknowledgeWorkStartup(threadId, runId, submittedAt);
    if (!mountedRef.current) return true;

    activeThreadIdRef.current = threadId;
    setActiveThreadId(threadId);
    updateActiveRunId(runId);
    const now = new Date().toISOString();
    setBundle((prev) => {
      const base: ThreadBundle = prev ?? {
        thread: {
          id: threadId,
          title: "",
          createdAt: now,
          updatedAt: now,
          lastMessageAt: now,
        },
        runs: [],
        messages: [
          {
            id: tempMessageId ?? `temp-${Date.now()}`,
            runId: null,
            role: "user",
            content: message,
            createdAt: now,
            ...(request?.fromForm ? { fromForm: true } : {}),
          },
        ],
        eventsByRun: {},
      };
      return {
        ...base,
        messages: [
          ...base.messages.map((item, index) =>
            index === base.messages.length - 1 &&
            item.role === "user" &&
            item.runId === null
              ? { ...item, runId }
              : item,
          ),
          {
            id: `assistant-${runId}`,
            runId,
            role: "assistant" as const,
            content: "",
            createdAt: now,
          },
        ],
        runs: [
          ...base.runs,
          {
            id: runId,
            backend: "ax",
            status: "running",
            error: null,
            createdAt: now,
            finishedAt: null,
            analysisMinutesSaved: null,
            analysisMinutesBasis: null,
            actorRole: actorRole ?? null,
          },
        ],
      };
    });

    await streamAndRefreshRun(threadId, runId, 0, 0);
    return true;
  }

  function resumeLatestInFlightRun(threadId: string, nextBundle: ThreadBundle) {
    const run = latestInFlightRun(nextBundle.runs);
    if (!run && sendingClaimedRef.current) return;
    const current = activeRunStreamRef.current;
    if (current && (!run || current.threadId !== threadId || current.runId !== run.id)) {
      current.close();
    }

    if (!run) {
      if (activeThreadIdRef.current === threadId) {
        setSending(false);
        updateActiveRunId(null);
      }
      return;
    }

    setStreamError(null);
    setSending(true);
    updateActiveRunId(run.id);
    if (current?.threadId === threadId && current.runId === run.id) {
      return;
    }
    // Keep the partial answer events already loaded from the server in bundle
    // and skip that prefix when the event stream replays stored events.
    const initialEvents = nextBundle.eventsByRun[run.id] ?? [];
    void streamAndRefreshRun(threadId, run.id, 0, initialEvents.length);
  }

  async function streamAndRefreshRun(
    threadId: string,
    runId: string,
    afterId: number,
    skipInitialCount = 0,
  ) {
    const result = await followRunEvents({
      activeRunStreamRef,
      threadId,
      runId,
      afterId,
      skipInitialCount,
      onEvent: applyIncomingEvent,
    });
    if (result !== "done" || !mountedRef.current) return;
    if (activeThreadIdRef.current !== threadId) return;

    setStreamError(null);
    updateActiveRunId(null);
    await loadThread(threadId);
    setSending(false);
    window.setTimeout(() => {
      if (!mountedRef.current || activeThreadIdRef.current !== threadId) return;
      void loadPendingMemories(threadId);
    }, 1500);
  }

  function applyIncomingEvent(runId: string, event: WorkEvent) {
    setBundle((prev) =>
      prev ? applyStreamEventToBundle(prev, runId, event) : prev,
    );

    if (event.type === "error") {
      setStreamError(event.message);
    }
    // A stop the operator asked for is not a failure.
    if (runWasCancelled(event)) setStreamError(null);
  }

  async function cancelRun() {
    if (!activeRunId) return;
    await fetch(`/api/v1/work/runs/${activeRunId}/cancel`, { method: "POST" });
  }

  async function decidePendingMemory(
    id: string,
    action: "accept" | "decline",
    overrides: { scope?: string; scopeId?: string | null } = {},
  ) {
    const res = await fetch("/api/v1/work/memories/decide", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id, action, ...overrides }),
    });
    if (!res.ok) return;
    if (activeThreadId) await loadPendingMemories(activeThreadId);
  }

  const seenId = useMemo(() => (inBotChat && bundle ? seenMessageId(bundle) : null), [inBotChat, bundle]);
  const runLookup = useMemo(() => {
    const map = new Map<string, RunRecord>();
    for (const run of bundle?.runs ?? []) map.set(run.id, run);
    return map;
  }, [bundle?.runs]);

  // The header neko acts out the turn: listening, thinking, searching,
  // working, speaking, then a short happy or error face when it ends.
  const setBotMood = useSetBotMood();
  const running = Boolean(sending || activeRunId);
  const latestRun = bundle?.runs[bundle.runs.length - 1] ?? null;
  const liveState: NekoState | null = running
    ? botStateForRun(bundle?.eventsByRun[activeRunId ?? latestRun?.id ?? ""] ?? [], true, false)
    : null;
  const [afterRun, setAfterRun] = useState<NekoState | null>(null);
  const wasRunningRef = useRef(false);
  useEffect(() => {
    const ended = wasRunningRef.current && !running;
    wasRunningRef.current = running;
    if (!ended) return;
    const face: NekoState = latestRun?.status === "failed" ? "error" : "happy";
    const show = window.setTimeout(() => setAfterRun(face), 0);
    const hide = window.setTimeout(() => setAfterRun(null), face === "error" ? 6000 : 3000);
    return () => {
      window.clearTimeout(show);
      window.clearTimeout(hide);
    };
  }, [running, latestRun?.status]);
  const botMood: NekoState = liveState ?? afterRun ?? (draft.trim() ? "listening" : "idle");
  useEffect(() => {
    if (inBotChat) setBotMood({ threadId: routeThreadId, state: botMood });
  }, [inBotChat, routeThreadId, botMood, setBotMood]);
  const workPhase =
    sending || activeRunId
      ? "running"
      : bundle?.messages.length
        ? "result"
        : "prompt";
  const workStateLabel =
    workPhase === "running"
      ? "OpenNeko is working"
      : workPhase === "result"
        ? "Answer available"
        : "Ready";
  const threadTitle =
    !bundle?.messages.length ||
    !bundle.thread.title.trim() ||
    /^untitled thread$/i.test(bundle.thread.title.trim())
      ? "Ask"
      : bundle.thread.title;

  if (!gateChecked) {
    return (
      <div className="work-gate-state" role="status">
        <span className="work-gate-mark" aria-hidden="true" />
        <strong>Loading work</strong>
        <p>Checking your workspace and agent context.</p>
      </div>
    );
  }

  if (gateError) {
    return (
      <div className="work-gate-state is-error" role="alert">
        <span className="work-gate-mark" aria-hidden="true" />
        <strong>Workspace unavailable</strong>
        <p>OpenNeko cannot reach the database. No work has been started.</p>
        <Button
          size="sm"
          onClick={() => { setGateError(null); setGateChecked(false); window.location.reload(); }}
        >
          Retry
        </Button>
      </div>
    );
  }

  return (
    <div className="work-command-surface">
      {threadBase === "/work" || bundle?.messages.length ? (
      <header className="work-command-head">
        <div className="work-command-copy">
          {inBotChat ? null : workPhase !== "prompt" ? (
            <div className="work-command-eyebrow">
              <span>Work</span>
              <span className="work-command-slash" aria-hidden="true">/</span>
              <span data-phase={workPhase}>{workStateLabel}</span>
            </div>
          ) : null}
          {inBotChat ? null : (
            <Tooltip content={threadTitle}>
              <h1>{threadTitle}</h1>
            </Tooltip>
          )}
        </div>
        <div className="work-command-actions">
          {bundle?.messages.length ? (
            <Button
              variant="secondary"
              className="work-command-action"
              onClick={toggleReasoning}
              aria-pressed={reasoningExpanded}
            >
              {reasoningExpanded ? <ChevronsDownUp aria-hidden="true" strokeWidth={1.9} /> : <ChevronsUpDown aria-hidden="true" strokeWidth={1.9} />}
              <span>{reasoningExpanded ? "Collapse reasoning" : "Expand reasoning"}</span>
            </Button>
          ) : null}
          {bundle?.messages.length ? (
            <Tooltip content="Save this thread as a PDF">
              <Button
                variant="secondary"
                className="work-command-action"
                onClick={() => void loadAllOlder().then(() => printThread())}
              >
                <Printer aria-hidden="true" strokeWidth={1.9} />
                <span>Save as PDF</span>
              </Button>
            </Tooltip>
          ) : null}
          {threadBase === "/work" ? (
          <Button
            variant="secondary"
            className="work-command-action"
            onClick={() => setHistoryOpen(true)}
            aria-expanded={historyOpen}
            aria-haspopup="dialog"
          >
            <History aria-hidden="true" strokeWidth={1.9} />
            <span>History</span>
          </Button>
          ) : null}
          {threadBase === "/work" && (activeThreadId || bundle?.messages.length) ? (
            <Button
              variant="primary"
              className="work-command-action is-primary"
              onClick={() => router.push(threadBase)}
            >
              <Plus aria-hidden="true" strokeWidth={2} />
              <span>New question</span>
            </Button>
          ) : null}
        </div>
      </header>
      ) : null}

      <WorkHistoryDrawer
        open={historyOpen}
        onClose={() => setHistoryOpen(false)}
      />

      <div className="work-transcript" ref={transcriptRef}>
        {bundle?.messages.length ? (
          <header className="work-print-head" aria-hidden="true">
            <span>OpenNeko · Ask</span>
            <h1>{threadTitle}</h1>
            {bundle.thread?.lastMessageAt ?? bundle.thread?.updatedAt ? (
              <LocalDateTime value={(bundle.thread.lastMessageAt ?? bundle.thread.updatedAt)!} />
            ) : null}
          </header>
        ) : null}
        {loadingThread && inBotChat ? (
          <SkeletonList rows={3} variant="row" label="Opening the chat" />
        ) : loadingThread ? (
          <div className="work-loading-state" role="status">
            <span />
            Loading the work trace
          </div>
        ) : !bundle?.messages.length && waitingQuestions.length === 0 && group ? (
          <EmptyState
            title={group.name}
            body={`${group.members.map((m) => m.name).join(", ")} are in this group. A bot answers when you write @ and its name.`}
          />
        ) : !bundle?.messages.length &&
          waitingQuestions.length === 0 &&
          threadBase !== "/work" ? (
          <BotGreeting
            threadId={routeThreadId}
            onPick={(text) => {
              setDraft(text);
              requestAnimationFrame(() => textareaRef.current?.focus());
            }}
          />
        ) : !bundle?.messages.length && waitingQuestions.length === 0 ? (
          <EmptyAsk
            onPick={(text) => {
              setDraft(text);
              requestAnimationFrame(() => textareaRef.current?.focus());
            }}
          />
        ) : null}
        {bundle?.hasOlder && !loadingThread ? (
          <div ref={olderSentinelRef} className="thread-older" role="status">
            {loadingOlder ? "Loading earlier messages" : ""}
          </div>
        ) : null}
        {bundle?.messages.length ? (
          bundle.messages.filter((message) => !message.waiting).flatMap((message, index, arr) => {
            const rows = (() => {
            if (message.role === "assistant" && message.runId) {
              // Assistant turns are reconstructed chronologically from the
              // run event stream (text segments interleaved with tool calls
              // and the final surface artifact). The persisted message
              // content is the fallback for runs missing event history.
              const events = bundle.eventsByRun[message.runId] ?? [];
              const run = runLookup.get(message.runId) ?? null;
              const isPending =
                (run ? isRunInFlight(run) : false) ||
                (sending && activeRunId === message.runId);
              const authorId =
                message.authorBotId ??
                run?.botId ??
                (group
                  ? namedMembers(
                      bundle.messages.slice(0, index).findLast((m) => m.role === "user")?.content ?? "",
                      group.members,
                    )[0]?.id
                  : undefined);
              const author = group?.members.find((m) => m.id === authorId) ?? null;
              const face = author ?? threadBot;
              const canAct = inBotChat && !bundle.readOnly && !isPending && isSavedMessage(message) && !!activeThreadId;
              return (
                <div
                  key={`${message.id}-${index}`}
                  data-message-id={message.id}
                  className="flex flex-col gap-2.5"
                >
                  {author ? <p className="chat-author-label">{author.name}</p> : null}
                  {run?.routineName ? (
                    <p className="chat-routine-label">Routine · {run.routineName}</p>
                  ) : null}
                  <RunTimeline
                    threadId={activeThreadId ?? ""}
                    run={run}
                    events={events}
                    pending={isPending}
                    fallbackContent={message.content}
                    reasoningExpanded={reasoningExpanded}
                    showTools={!inBotChat}
                    actions={
                      canAct
                        ? {
                            reaction: message.reaction ?? null,
                            completedAt: isPending ? null : run?.finishedAt ?? message.createdAt ?? null,
                            latest: index === arr.length - 1,
                            onCopy: message.content.trim() ? () => void copyUserMessage(message.content) : undefined,
                            onReply: () => startReply(message, author?.name ?? threadBot?.name ?? assistantName),
                            onReact: (reaction) => void react(activeThreadId!, message.id, message.reaction ?? null, reaction),
                          }
                        : undefined
                    }
                    avatar={
                      face ? (
                        <BotAvatar
                          coat={face.coat}
                          pattern={face.pattern}
                          size={26}
                          state={botStateForRun(events, isPending, run?.status === "failed")}
                          animated={isPending}
                          interactive={false}
                          aria-hidden
                        />
                      ) : undefined
                    }
                  />
                </div>
              );
            }
            if (message.fromForm) return null;
            if (message.role === "service") {
              return (
                <div key={`${message.id}-${index}`} data-message-id={message.id} className="flex flex-col gap-2.5">
                  <p className="chat-author-label">{serviceAuthor(message)}</p>
                  <Card variant="inset" padding="compact">
                    <p className="whitespace-pre-wrap break-words text-ui-body-sm">{message.content}</p>
                  </Card>
                </div>
              );
            }
            const isPersistedUser =
              message.role === "user" &&
              !!message.runId &&
              !message.id.startsWith("temp-");
            // Briefing-card context messages: when the user opens a
            // deep-dive from the dashboard, the seed message stored at
            // thread-creation time encodes the full card payload after
            // the BRIEFING_CARD_SENTINEL marker. Render it as a real
            // BriefingCard so the user sees the same chrome they
            // clicked, not the raw JSON.
            const briefingCardCtx =
              message.role === "user"
                ? parseBriefingCardMessage(message.content)
                : null;
            const clarificationReply =
              message.role === "user"
                ? parseClarificationReply(message.content)
                : null;
            // If this user message's run terminated (cancelled/failed)
            // and the next message is NOT the assistant reply for it,
            // render a status badge so the cancelled run is visible.
            const orphanRun =
              message.role === "user" && message.runId
                ? runLookup.get(message.runId)
                : null;
            const nextIsAssistantForRun =
              arr[index + 1]?.role === "assistant" &&
              arr[index + 1]?.runId === message.runId;
            const showRunBadge =
              orphanRun &&
              !nextIsAssistantForRun &&
              (orphanRun.status === "cancelled" ||
                orphanRun.status === "failed");
            return [
              <div
                key={`${message.id}-${index}`}
                data-message-id={message.id}
                className="flex flex-col gap-2.5"
              >
                {briefingCardCtx ? (
                  <div className="flex flex-col gap-2 mb-1">
                    <div className="inline-flex items-center gap-2.5 font-display text-ui-caption font-semibold text-text3">
                      <span aria-hidden="true" className="w-6 h-px bg-border" />
                      From your briefing
                    </div>
                    <BriefingCard ins={briefingCardCtx} index={0} />
                  </div>
                ) : (
                  <MessageBubble
                    message={message}
                    latest={index === arr.length - 1}
                    assistantName={threadBot?.name ?? assistantName}
                    onOpenQuote={(id) => void openQuote(id)}
                    onReply={
                      inBotChat && !bundle.readOnly && isSavedMessage(message)
                        ? () => startReply(message, "You")
                        : undefined
                    }
                    onCopy={
                      isPersistedUser
                        ? () =>
                            void copyUserMessage(
                              clarificationReply
                                ? clarificationReply.map(({ question, answer }) => `${question}\n${answer}`).join("\n\n")
                                : stripWorkMentionBlock(message.content),
                            )
                        : undefined
                    }
                    onRetry={
                      isPersistedUser && !sending && !bundle?.readOnly
                        ? () =>
                            void retryOrEditUserMessage(
                              message.id,
                              message.content,
                              message.replyTo ?? null,
                            )
                        : undefined
                    }
                    onEdit={
                      isPersistedUser && !sending && !clarificationReply && !bundle?.readOnly
                        ? (text) =>
                            void retryOrEditUserMessage(message.id, text, message.replyTo ?? null)
                        : undefined
                    }
                  />
                )}
                {message.id === seenId ? <p className="chat-seen">Seen</p> : null}
              </div>,
              ...(showRunBadge && orphanRun
                ? [
                    <div
                      key={`run-status-${orphanRun.id}`}
                      className={`rounded-xl px-3 py-1.5 text-xs mx-auto mb-1 w-fit tracking-[0.01em] ${
                        orphanRun.status === "cancelled"
                          ? "bg-neutral-soft text-text2"
                          : "bg-warn-soft text-warn-ink"
                      }`}
                    >
                      {orphanRun.status === "cancelled"
                        ? "Cancelled by user"
                        : `Run failed${orphanRun.error ? `: ${orphanRun.error}` : ""}`}
                    </div>,
                  ]
                : []),
            ];
          })();
            const previous = index > 0 ? arr[index - 1] : null;
            if (!message.createdAt || (previous?.createdAt && sameLocalDay(previous.createdAt, message.createdAt))) return rows;
            return [<DayChip key={`day-${message.id}`} value={message.createdAt} />, ...(Array.isArray(rows) ? rows : [rows])];
          })
        ) : null}

        {(bundle?.messages ?? []).filter((message) => message.waiting && !message.fromForm).map((message) => (
          <div key={message.id} data-testid="held-message" className="flex flex-col gap-2">
            <MessageBubble message={message} assistantName={threadBot?.name ?? assistantName} />
            <div
              role="status"
              aria-live="polite"
              className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-2.5 rounded-xl border border-border bg-neutral-soft px-3 py-1.5 text-ui-caption font-medium text-text2"
            >
              <Clock className="size-3.5 shrink-0" aria-hidden="true" strokeWidth={2} />
              <span>{`Waiting. ${threadBot?.name ?? assistantName} reads this next.`}</span>
            </div>
          </div>
        ))}
        {storageBroken && queuedQuestions.length > 0 ? (
          <div
            role="alert"
            data-testid="offline-storage-broken"
            className="ml-auto max-w-full rounded-xl border border-border bg-warn-soft px-3 py-1.5 text-ui-caption font-medium text-warn-ink"
          >
            This browser cannot save questions that wait for the network. If you reload or close
            this page, they are lost.
          </div>
        ) : null}
        {offlineLosses.expired + offlineLosses.otherUser > 0 ? (
          <OfflineLossNotice losses={offlineLosses} onDismiss={dismissOfflineQueueLosses} />
        ) : null}
        {failedElsewhere.length > 0 ? <OfflineFailedElsewhere items={failedElsewhere} /> : null}
        {queuedQuestions.map((item) => (
          <div
            key={item.id}
            data-testid="offline-queued-question"
            className="flex flex-col gap-2"
          >
            <MessageBubble
              message={queuedMessage(item)}
              assistantName={threadBot?.name ?? assistantName}
            />
            {item.status === "failed" ? (
              <div
                role="alert"
                data-testid="offline-failed-status"
                className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-2.5 rounded-xl border border-border bg-warn-soft px-3 py-1.5 text-ui-caption font-medium text-warn-ink"
              >
                <span>{item.error ?? "The server refused this question."}</span>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => retryOfflineQuestion(item.id)}
                  aria-label="Send refused question again"
                >
                  Retry
                </Button>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => void cancelOfflineQuestion(item.id)}
                  aria-label="Remove refused question"
                >
                  Remove
                </Button>
              </div>
            ) : (
              <div
                role="status"
                aria-live="polite"
                data-testid="offline-waiting-status"
                className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-2.5 rounded-xl border border-border bg-warn-soft px-3 py-1.5 text-ui-caption font-medium text-warn-ink"
              >
                <Clock className="size-3.5 shrink-0" aria-hidden="true" strokeWidth={2} />
                <span>
                  {item.retryAt
                    ? "Server busy, will send again shortly"
                    : "Waiting for network — will send once online"}
                </span>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => void cancelOfflineQuestion(item.id)}
                  aria-label="Cancel waiting question"
                >
                  Cancel
                </Button>
              </div>
            )}
          </div>
        ))}

        {streamError ? <WorkFailureNotice message={streamError} /> : null}
        <div ref={endRef} />
      </div>

      <div className="work-composer">
        {inBotChat && bundle?.messages.length ? <ThreadJump onTop={loadAllOlder} /> : null}
        {pendingMemories.length > 0 ? (
          <PendingMemoryPanel
            pending={pendingMemories}
            threadId={activeThreadId}
            onDecide={(id, action, overrides) =>
              void decidePendingMemory(id, action, overrides)
            }
          />
        ) : null}

        {bundle?.readOnly ? (
          <p className="work-read-only" role="note">
            Another person owns this thread. You can read it.
          </p>
        ) : (
        <WorkComposer
          chatKey={activeThreadId}
          textareaRef={textareaRef}
          draft={draft}
          files={files}
          setFiles={setFiles}
          sending={sending}
          offline={!isOnline}
          mentions={mentions}
          busyLabel={group ? "Writing an answer" : threadBot ? `${threadBot.name} is writing` : undefined}
          sendWhileBusy={Boolean(threadBot) && !group}
          placeholder={
            sending && !threadBot && !group
              ? `${assistantName} is working…`
              : group
                ? "Write to the group. Name a bot with @…"
                : threadBot
                ? `Ask ${threadBot.name}…`
                : "Ask a question or describe a task…"
          }
          assistantName={assistantName}
          quote={replyQuote}
          quoteAuthorFallback={threadBot?.name ?? assistantName}
          onDropQuote={() => setReplyQuote(null)}
          onSend={() => void sendMessage()}
          onStop={() => void cancelRun()}
          onAttachError={setStreamError}
        />
        )}
      </div>
    </div>
  );
}
