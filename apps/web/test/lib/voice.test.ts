import { describe, expect, it } from "vitest";
import { languageFor } from "@/lib/voice/language";
import { turnEnd } from "@/lib/voice/turn-end";
import { EMPTY_TRANSCRIPT, applyVoiceEvents, insertSpoken, transcriptText } from "@/lib/voice/transcript";

const words = (...texts: string[]) => texts.map((text) => ({ text }));

describe("voice input", () => {
  it("uses the saved language, then the browser language, then English", () => {
    expect(languageFor("en", "ar-AE")).toBe("en");
    expect(languageFor(null, "ar-AE")).toBe("ar");
    expect(languageFor(null, "arn")).toBe("en");
    expect(languageFor("fr", "de")).toBe("en");
  });

  it("replaces open words and keeps final ones", () => {
    let t = applyVoiceEvents(EMPTY_TRANSCRIPT, [{ type: "partial", open: words("Show"), tail: words("me") }]);
    expect(transcriptText(t)).toBe("Show me");
    t = applyVoiceEvents(t, [{ type: "commit", words: words("Show", "me", "stock.") }, { type: "eou", p: 0.9 }]);
    t = applyVoiceEvents(t, [{ type: "partial", open: [], tail: [{ text: "Now" }, { text: "!", join: true }] }]);
    expect(transcriptText(t)).toBe("Show me stock. Now!");
    expect(transcriptText(applyVoiceEvents(t, [{ type: "replace", words: words("Done.") }]))).toBe("Done.");
  });

  it("puts the words at the caret with single spaces", () => {
    expect(insertSpoken("", "Hello.", "")).toEqual({ value: "Hello.", caret: 6 });
    expect(insertSpoken("Ask", "now", "please")).toEqual({ value: "Ask now please", caret: 7 });
    expect(insertSpoken("Ask ", "now", " please")).toEqual({ value: "Ask now please", caret: 7 });
    expect(insertSpoken("Ask", "", " please")).toEqual({ value: "Ask please", caret: 3 });
  });
});

describe("the end of a turn", () => {
  const piece = (level: number) => new Float32Array(640).fill(level);
  const play = (turn: ReturnType<typeof turnEnd>, seconds: number, level: number) => {
    let last = "talking";
    for (let i = 0; i < Math.round(seconds / 0.04); i++) last = turn.hear(piece(level));
    return last;
  };
  const QUIET = 0.0005;
  const VOICE = 0.05;
  function said(judged: boolean, p?: number, autoSend = true) {
    const turn = turnEnd({ judged, autoSend });
    play(turn, 0.4, QUIET);
    play(turn, 1, VOICE);
    turn.read(p === undefined ? [] : [{ type: "eou", p }], "Show me the orders");
    return turn;
  }

  it("counts down, then ends, after a complete sentence", () => {
    const turn = said(true, 0.9);
    expect(play(turn, 1.8, QUIET)).toBe("talking");
    expect(play(turn, 1, QUIET)).toBe("countdown");
    expect(play(turn, 1.5, QUIET)).toBe("ended");
  });

  it("waits through a pause in the middle of a sentence, then gives up", () => {
    const turn = said(true, 0.2);
    expect(play(turn, 9, QUIET)).toBe("talking");
    expect(play(turn, 2, QUIET)).toBe("gave-up");
  });

  it("waits after a word that cannot end a request", () => {
    for (const text of ["Show me the orders for.", "Show the stock and", "أريني الطلبات من"]) {
      const turn = said(true, 0.9);
      turn.read([], text);
      expect(play(turn, 9, QUIET)).toBe("talking");
      expect(play(turn, 2, QUIET)).toBe("gave-up");
    }
  });

  it("stops the countdown when the person talks again, before any new word", () => {
    const turn = said(true, 0.9);
    expect(play(turn, 3, QUIET)).toBe("countdown");
    expect(play(turn, 0.2, VOICE)).toBe("talking");
    turn.read([{ type: "eou", p: 0.1 }], "Show me the orders for");
    expect(play(turn, 9, QUIET)).toBe("talking");
  });

  it("does not restart for a new comma or capital", () => {
    const turn = said(true, 0.9);
    expect(play(turn, 3, QUIET)).toBe("countdown");
    turn.read([], "Show me, the orders.");
    expect(play(turn, 0.04, QUIET)).toBe("countdown");
  });

  it("waits longer in a language whose pack does not judge sentences", () => {
    const turn = said(false);
    expect(play(turn, 3.8, QUIET)).toBe("talking");
    expect(play(turn, 1, QUIET)).toBe("countdown");
    expect(play(turn, 1.5, QUIET)).toBe("ended");
  });

  it("never sends when no word was heard", () => {
    expect(play(turnEnd({ judged: false, autoSend: true }), 20, QUIET)).toBe("gave-up");
  });

  it("works over steady background noise", () => {
    const turn = turnEnd({ judged: true, autoSend: true });
    play(turn, 1, 0.01);
    play(turn, 1, VOICE);
    turn.read([{ type: "eou", p: 0.9 }], "Hello");
    expect(play(turn, 5, 0.01)).toBe("ended");
  });

  it("ignores key clicks", () => {
    const turn = said(true, 0.9);
    let last = "talking";
    for (let i = 0; i < 9; i++) {
      play(turn, 0.08, VOICE);
      last = play(turn, 0.4, QUIET);
    }
    expect(last).toBe("ended");
  });

  it("never sends when the switch is off, and gives up after a long silence", () => {
    const turn = said(true, 0.9, false);
    expect(play(turn, 9, QUIET)).toBe("talking");
    expect(play(turn, 2, QUIET)).toBe("gave-up");
  });
});
