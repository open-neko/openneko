// Resamples the microphone to 16 kHz mono and posts 40 ms pieces.
class MicWorklet extends AudioWorkletProcessor {
  constructor() {
    super();
    this.step = sampleRate / 16000;
    this.at = 0;
    this.lastRaw = 0;
    this.lastSmooth = 0;
    this.out = [];
  }

  process(inputs) {
    const input = inputs[0][0];
    if (!input) return true;
    const n = input.length;
    const smooth = new Float32Array(n);
    for (let i = 0; i < n; i++) {
      const before = i > 0 ? input[i - 1] : this.lastRaw;
      const after = i + 1 < n ? input[i + 1] : input[i];
      smooth[i] = this.step >= 2 ? (before + input[i] + after) / 3 : input[i];
    }
    let at = this.at;
    while (at < n - 1) {
      const k = Math.floor(at);
      const from = k < 0 ? this.lastSmooth : smooth[k];
      this.out.push(from + (smooth[k + 1] - from) * (at - k));
      at += this.step;
    }
    this.at = at - n;
    this.lastRaw = input[n - 1];
    this.lastSmooth = smooth[n - 1];
    if (this.out.length >= 640) {
      const piece = Float32Array.from(this.out);
      this.out = [];
      this.port.postMessage(piece, [piece.buffer]);
    }
    return true;
  }
}

registerProcessor("mic-worklet", MicWorklet);
