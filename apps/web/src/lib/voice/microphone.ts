export type Microphone = { close(): void };

const SILENT_SAMPLES = 2 * 16_000;
const SILENT_PEAK = 0.001;

export function canUseVoice(): boolean {
  return (
    typeof window !== "undefined" &&
    window.isSecureContext &&
    Boolean(navigator.mediaDevices?.getUserMedia) &&
    typeof AudioWorkletNode !== "undefined" &&
    typeof WebAssembly !== "undefined" &&
    typeof DecompressionStream !== "undefined" &&
    typeof caches !== "undefined"
  );
}

async function open(raw: boolean, onPiece: (pcm: Float32Array) => void, onEnded: () => void): Promise<Microphone> {
  const context = new AudioContext();
  let stream: MediaStream | null = null;
  const close = () => {
    stream?.getTracks().forEach((track) => track.stop());
    if (context.state !== "closed") void context.close();
  };
  try {
    stream = await navigator.mediaDevices.getUserMedia({
      audio: raw ? { echoCancellation: false, noiseSuppression: false, autoGainControl: false } : true,
    });
    await context.audioWorklet.addModule("/mic-worklet.js");
    const node = new AudioWorkletNode(context, "mic-worklet");
    node.port.onmessage = (event: MessageEvent<Float32Array>) => onPiece(event.data);
    stream.getAudioTracks()[0]?.addEventListener("ended", onEnded);
    context.createMediaStreamSource(stream).connect(node);
    if (context.state === "suspended") await context.resume();
    return { close };
  } catch (error) {
    close();
    throw error;
  }
}

/**
 * The engine expects unprocessed sound. Some devices give only silence that
 * way, so two silent seconds reopen the microphone with browser processing.
 */
export async function openMicrophone(handlers: {
  onPiece: (pcm: Float32Array) => void;
  onSilent: () => void;
  onEnded: () => void;
}): Promise<Microphone> {
  let closed = false;
  let raw = true;
  let peak = 0;
  let heard = 0;
  let microphone: Microphone | null = null;

  const onPiece = (pcm: Float32Array) => {
    if (closed) return;
    if (peak < SILENT_PEAK) {
      for (const sample of pcm) peak = Math.max(peak, Math.abs(sample));
      heard += pcm.length;
      if (peak < SILENT_PEAK && heard >= SILENT_SAMPLES) {
        heard = 0;
        if (raw) {
          raw = false;
          microphone?.close();
          void open(false, onPiece, handlers.onEnded).then(
            (next) => {
              microphone = next;
              if (closed) next.close();
            },
            handlers.onSilent,
          );
        } else {
          handlers.onSilent();
        }
      }
    }
    handlers.onPiece(pcm);
  };

  microphone = await open(true, onPiece, handlers.onEnded);
  return {
    close() {
      closed = true;
      microphone?.close();
    },
  };
}
