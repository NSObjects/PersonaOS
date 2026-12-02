import type { RealTimeVADOptions } from '@ricky0123/vad-web';

const positiveSpeechThreshold = 0.3;

export type SpeechEndTiming = {
  lastSpeechFrameMs?: number;
  endpointMs: number;
};

type SpeechCallbacks = {
  onReady?: () => void;
  onStart?: () => void;
  onEnd?: (timing: SpeechEndTiming) => void;
  onMisfire?: () => void;
};

// The caller owns the microphone. Silero only observes its PCM and never
// opens a second input or stops tracks when its detector is disposed.
export async function watchSileroSpeech(
  stream: MediaStream,
  callbacks: SpeechCallbacks,
): Promise<() => void> {
  const context = new AudioContext();
  let closed = false;
  let ready = false;
  let lastSpeechFrameMs: number | undefined;
  let vad: { destroy(): Promise<void> } | undefined;
  const cleanup = () => {
    if (closed) return;
    closed = true;
    void (async () => {
      try {
        await vad?.destroy();
      } finally {
        await context.close().catch(() => undefined);
      }
    })().catch(() => undefined);
  };
  try {
    await context.resume();
    const { MicVAD } = await import('@ricky0123/vad-web');
    const assetPath = '/vad/';
    const options: Partial<RealTimeVADOptions> = {
      model: 'v5',
      baseAssetPath: assetPath,
      onnxWASMBasePath: assetPath,
      startOnLoad: false,
      // Require the real-time worklet path; do not silently switch to the
      // higher-latency ScriptProcessor fallback. Manual capture remains available.
      processorType: 'AudioWorklet',
      audioContext: context,
      getStream: async () => stream,
      pauseStream: async () => {},
      resumeStream: async () => stream,
      redemptionMs: 700,
      positiveSpeechThreshold,
      minSpeechMs: 150,
      preSpeechPadMs: 300,
      submitUserSpeechOnPause: false,
      ortConfig: (ort) => {
        ort.env.wasm.numThreads = 1;
        ort.env.logLevel = 'error';
      },
      // Confirm that the model actually processed a frame, not just that
      // its assets were downloaded or the microphone was connected.
      onFrameProcessed: ({ isSpeech }) => {
        if (closed) return;
        if (isSpeech >= positiveSpeechThreshold) lastSpeechFrameMs = performance.now();
        if (!ready) {
          ready = true;
          callbacks.onReady?.();
        }
      },
      onSpeechRealStart: () => { if (!closed) callbacks.onStart?.(); },
      onSpeechEnd: () => {
        if (!closed) callbacks.onEnd?.({ lastSpeechFrameMs, endpointMs: performance.now() });
        lastSpeechFrameMs = undefined;
      },
      onVADMisfire: () => {
        lastSpeechFrameMs = undefined;
        if (!closed) callbacks.onMisfire?.();
      },
    };
    const detector = await MicVAD.new(options);
    vad = detector;
    await detector.start();
    if (!detector.listening) throw new Error('Silero VAD did not start');
    return cleanup;
  } catch (error) {
    cleanup();
    throw error;
  }
}
