"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { ActionGroup } from "@/components/ui/action-group";
import { EmptyState } from "@/components/ui/empty";
import { SkeletonList } from "@/components/ui/skeleton";

type Computer = { available: boolean; state: "awake" | "asleep" | "none"; url: string; title: string; held: boolean };

// The keys that the screen takes from the keyboard of a person who holds the computer.
const KEYS: Record<string, string> = {
  Enter: "Return",
  Backspace: "BackSpace",
  Tab: "Tab",
  Escape: "Escape",
  Delete: "Delete",
  ArrowUp: "Up",
  ArrowDown: "Down",
  ArrowLeft: "Left",
  ArrowRight: "Right",
  PageUp: "Prior",
  PageDown: "Next",
  Home: "Home",
  End: "End",
};

export default function ComputerView() {
  const [computer, setComputer] = useState<Computer | null>(null);
  const [picture, setPicture] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pictureRef = useRef<string | null>(null);

  const load = useCallback(async () => {
    const res = await fetch("/api/v1/my/computer", { cache: "no-store" }).catch(() => null);
    if (res?.ok) setComputer((await res.json()) as Computer);
    else setError("The computer did not answer. Try again.");
  }, []);

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      const res = await fetch("/api/v1/my/computer", { cache: "no-store" }).catch(() => null);
      if (cancelled) return;
      if (res?.ok) setComputer((await res.json()) as Computer);
      else setError("The computer did not answer. Try again.");
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const awake = computer?.state === "awake";
  useEffect(() => {
    if (!awake) return;
    let stopped = false;
    let timer = 0;
    let count = 0;
    async function next() {
      if (stopped) return;
      if (document.visibilityState === "visible") {
        // The page of the browser changes while a bot or the person works.
        if (++count % 5 === 0) void load();
        const res = await fetch("/api/v1/my/computer/screen", { cache: "no-store" }).catch(() => null);
        if (stopped) return;
        if (res?.ok) {
          const url = URL.createObjectURL(await res.blob());
          if (pictureRef.current) URL.revokeObjectURL(pictureRef.current);
          pictureRef.current = url;
          setPicture(url);
        } else if (res?.status === 409) {
          void load();
        }
      }
      timer = window.setTimeout(next, 1000);
    }
    void next();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [awake, load]);

  useEffect(
    () => () => {
      if (pictureRef.current) URL.revokeObjectURL(pictureRef.current);
    },
    [],
  );

  async function change(body: { awake?: boolean; held?: boolean }) {
    setBusy(true);
    setError(null);
    const res = await fetch("/api/v1/my/computer", {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }).catch(() => null);
    if (res?.ok) setComputer((await res.json()) as Computer);
    else setError("The computer did not answer. Try again.");
    if (body.awake === false) setPicture(null);
    setBusy(false);
  }

  function send(input: Record<string, unknown>) {
    void fetch("/api/v1/my/computer/input", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }).then((res) => {
      if (res.status === 409) void load();
    });
  }

  if (computer === null) {
    return (
      <main className="chat-create">
        <h1 className="chat-home-title">Your computer</h1>
        {error ? <p role="alert" className="bot-info-copy">{error}</p> : <SkeletonList rows={2} variant="row" label="Loading the computer" />}
      </main>
    );
  }
  if (!computer.available) {
    return (
      <main className="chat-create">
        <h1 className="chat-home-title">Your computer</h1>
        <EmptyState
          title="This install has no computer"
          body="An admin can add the computer service. Your bots then use a browser of their own for you."
        />
      </main>
    );
  }

  const held = computer.held;
  return (
    <main className="chat-create chat-computer">
      <h1 className="chat-home-title">Your computer</h1>
      <p className="bot-info-copy">
        Your bots work for you in this browser. You can watch them, and you can take over. While you hold the
        computer, your bots wait.
      </p>
      {error ? <p role="alert" className="bot-info-copy">{error}</p> : null}
      {awake ? (
        <>
          <ActionGroup align="start">
            {held ? (
              <Button variant="primary" disabled={busy} onClick={() => void change({ held: false })}>
                Give back
              </Button>
            ) : (
              <Button variant="secondary" disabled={busy} onClick={() => void change({ held: true })}>
                Take over
              </Button>
            )}
            <Button variant="ghost" disabled={busy} onClick={() => void change({ awake: false, held: false })}>
              Sleep
            </Button>
          </ActionGroup>
          <p className="chat-computer-status" aria-live="polite">
            {held ? "You hold the computer. Click the screen and type." : "Your bots hold the computer."}
            {computer.title ? ` Page: ${computer.title}` : ""}
          </p>
          <button
            type="button"
            data-ui-bespoke-reason="The picture of the screen takes a click at a point and the keys of the keyboard"
            className={`chat-computer-screen${held ? " is-held" : ""}`}
            aria-label={held ? "Screen of your computer. Click and type to use it." : "Screen of your computer"}
            aria-disabled={!held}
            onClick={(event) => {
              if (!held) return;
              const box = event.currentTarget.getBoundingClientRect();
              send({ kind: "click", x: (event.clientX - box.left) / box.width, y: (event.clientY - box.top) / box.height });
            }}
            onWheel={(event) => {
              if (!held) return;
              const box = event.currentTarget.getBoundingClientRect();
              send({
                kind: "scroll",
                x: (event.clientX - box.left) / box.width,
                y: (event.clientY - box.top) / box.height,
                dy: Math.sign(event.deltaY),
              });
            }}
            onKeyDown={(event) => {
              if (!held || event.metaKey || event.ctrlKey || event.altKey) return;
              const key = KEYS[event.key];
              if (key) send({ kind: "key", key });
              else if (event.key.length === 1) send({ kind: "text", text: event.key });
              else return;
              event.preventDefault();
            }}
          >
            {picture ? (
              <img src={picture} alt="" draggable={false} />
            ) : (
              <span className="chat-computer-wait">The screen loads…</span>
            )}
          </button>
        </>
      ) : (
        <>
          <p className="chat-computer-status">The computer sleeps. It keeps its sign-ins and its files.</p>
          <ActionGroup align="start">
            <Button variant="primary" disabled={busy} onClick={() => void change({ awake: true })}>
              {busy ? "Waking…" : "Wake"}
            </Button>
          </ActionGroup>
        </>
      )}
    </main>
  );
}
