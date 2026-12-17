"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { ActionGroup } from "@/components/ui/action-group";
import { EmptyState } from "@/components/ui/empty";
import { SkeletonList } from "@/components/ui/skeleton";
import { onPersonEvent } from "@/lib/person-events";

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

/** The place of a pointer on the picture as two fractions, or null when the pointer is on the border around it. */
function pointOnPicture(event: { clientX: number; clientY: number; currentTarget: Element }) {
  const img = event.currentTarget.querySelector("img");
  if (!img || !img.naturalWidth || !img.naturalHeight) return null;
  const box = img.getBoundingClientRect();
  const scale = Math.min(box.width / img.naturalWidth, box.height / img.naturalHeight);
  const width = img.naturalWidth * scale;
  const height = img.naturalHeight * scale;
  const x = (event.clientX - box.left - (box.width - width) / 2) / width;
  const y = (event.clientY - box.top - (box.height - height) / 2) / height;
  return x < 0 || x > 1 || y < 0 || y > 1 ? null : { x, y };
}

export default function ComputerView() {
  const [computer, setComputer] = useState<Computer | null>(null);
  const [stream, setStream] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const stage = useRef<HTMLDivElement | null>(null);
  const [full, setFull] = useState(false);
  const [canFill, setCanFill] = useState(false);
  useEffect(() => {
    const read = () => {
      setCanFill(document.fullscreenEnabled === true);
      setFull(document.fullscreenElement !== null && document.fullscreenElement === stage.current);
    };
    read();
    document.addEventListener("fullscreenchange", read);
    return () => document.removeEventListener("fullscreenchange", read);
  }, []);

  // A read that started before a change must not undo what the change showed.
  const turn = useRef(0);
  const load = useCallback(async () => {
    const mine = ++turn.current;
    const res = await fetch("/api/v1/my/computer", { cache: "no-store" }).catch(() => null);
    if (mine !== turn.current) return;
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
  // The server tells this client when the computer wakes, sleeps, changes
  // its page or changes hands.
  useEffect(
    () =>
      onPersonEvent((event) => {
        if (event.type === "computer" || event.type === "resync") void load();
      }),
    [load],
  );

  async function change(body: { awake?: boolean; held?: boolean }) {
    setBusy(true);
    setError(null);
    const res = await fetch("/api/v1/my/computer", {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }).catch(() => null);
    turn.current += 1;
    if (res?.ok) setComputer((await res.json()) as Computer);
    else setError("The computer did not answer. Try again.");
    if (body.awake === true) setStream((n) => n + 1);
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
        <div ref={stage} className="chat-computer-stage">
          <div className="chat-computer-bar">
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
              {full ? null : (
                <Button variant="ghost" disabled={busy} onClick={() => void change({ awake: false, held: false })}>
                  Sleep
                </Button>
              )}
              {canFill ? (
                <Button
                  variant="ghost"
                  onClick={() => void (full ? document.exitFullscreen() : stage.current?.requestFullscreen())?.catch(() => {})}
                >
                  {full ? "Leave full screen" : "Full screen"}
                </Button>
              ) : null}
            </ActionGroup>
            <p className="chat-computer-status" aria-live="polite">
              {held ? "You hold the computer. Click the screen and type." : "Your bots hold the computer."}
              {computer.title ? ` Page: ${computer.title}` : ""}
            </p>
          </div>
          <button
            type="button"
            data-ui-bespoke-reason="The picture of the screen takes a click at a point and the keys of the keyboard"
            className={`chat-computer-screen${held ? " is-held" : ""}`}
            aria-label={held ? "Screen of your computer. Click and type to use it." : "Screen of your computer"}
            aria-disabled={!held}
            onClick={(event) => {
              const point = held ? pointOnPicture(event) : null;
              if (point) send({ kind: "click", ...point });
            }}
            onWheel={(event) => {
              const point = held ? pointOnPicture(event) : null;
              if (point) send({ kind: "scroll", ...point, dy: Math.sign(event.deltaY) });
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
            <img
              key={stream}
              src={`/api/v1/my/computer/screen/stream?view=${stream}`}
              alt=""
              draggable={false}
              onError={() => void load()}
            />
          </button>
        </div>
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
