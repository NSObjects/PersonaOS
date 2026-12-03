// Capture Opus natively. The server accepts Ogg Opus or WebM/Opus,
// remuxing WebM without re-encoding before sending to go-speech.
import { type SpeechEndTiming, watchSileroSpeech } from './sileroVad';

const opusTypes = ['audio/ogg;codecs=opus', 'audio/webm;codecs=opus'];
const maxRecordingBytes = 1 << 20;

export function selectOpusMimeType(supports: (type: string) => boolean): string {
  return opusTypes.find((type) => supports(type)) ?? '';
}

export type EndpointStatus = 'loading' | 'ready' | 'unavailable';

export type RecordingSession = {
  readonly mimeType: string;
  stop(): Promise<Blob | null>;
  cancel(): void;
};

export async function startOpusRecording(
  signal?: AbortSignal,
  beforeStart?: (mime: string) => Promise<((chunk: Blob) => void) | undefined>,
  onSpeechEnd?: (timing: SpeechEndTiming) => void,
  sharedMicrophone?: MediaStream,
  onEndpointStatus?: (status: EndpointStatus) => void,
): Promise<RecordingSession> {
  if (signal?.aborted) throw new Error('Opus recording canceled');
  if (typeof MediaRecorder === 'undefined') {
    throw new Error('This browser does not support Opus recording');
  }
  const mimeType = selectOpusMimeType((type) => MediaRecorder.isTypeSupported(type));
  if (!mimeType) {
    throw new Error('This browser does not support Ogg Opus or WebM Opus recording');
  }
  // A continuous listener owns its stream; a single turn must not stop it.
  const microphone = sharedMicrophone ?? await navigator.mediaDevices.getUserMedia({
    audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true },
  });
  let microphoneReleased = false;
  const releaseMicrophone = () => {
    if (microphoneReleased) return;
    microphoneReleased = true;
    if (!sharedMicrophone) microphone.getTracks().forEach((track) => { track.stop(); });
  };
  if (signal?.aborted) {
    releaseMicrophone();
    throw new Error('Opus recording canceled');
  }
  try {
    const media = new MediaRecorder(microphone, {
      mimeType, audioBitsPerSecond: 24000,
    });
    let send: ((chunk: Blob) => void) | undefined;
    const chunks: Blob[] = [];
    let total = 0;
    let canceled = false;
    let stopping = false;
    let failed = false;
    let released = false;
    let stopEndpoint: (() => void) | undefined;
    const release = () => {
      if (released) return;
      released = true;
      stopEndpoint?.();
      signal?.removeEventListener('abort', abortCapture);
      releaseMicrophone();
    };
    const abortCapture = () => {
      canceled = true;
      if (media.state !== 'inactive') media.stop();
      release();
    };
    media.ondataavailable = (event) => {
      if (canceled || failed || !event.data.size) return;
      total += event.data.size;
      if (total > maxRecordingBytes) { failed = true; return; }
      try {
        if (send) send(event.data);
        else chunks.push(event.data);
      } catch {
        failed = true;
      }
    };
    media.onerror = () => { failed = true; };
    media.onstop = release;
    media.start(100);
    signal?.addEventListener('abort', abortCapture, { once: true });
    if (signal?.aborted) {
      abortCapture();
      throw new Error('Opus recording canceled');
    }

    // Capture while the ASR transport is connecting, then replay the bounded
    // chunks in order. Do not drop the beginning of the container or speech.
    try {
      send = await beforeStart?.(mimeType);
      if (signal?.aborted || canceled) throw new Error('Opus recording canceled');
      if (failed || released) throw new Error('Opus recording failed');
      if (send) {
        for (const chunk of chunks) send(chunk);
        chunks.length = 0;
      }
    } catch (error) {
      abortCapture();
      throw error;
    }

    if (onSpeechEnd) {
      const report = (status: EndpointStatus) => {
        if (!released && !stopping && !canceled) onEndpointStatus?.(status);
      };
      if (typeof AudioContext === 'undefined') {
        report('unavailable');
      } else {
        report('loading');
        // Manual stop remains available if local inference fails.
        void watchSileroSpeech(microphone, {
          onReady: () => report('ready'),
          onEnd: (timing) => {
            if (!released && !stopping && !canceled) onSpeechEnd(timing);
          },
        }).then((cleanup) => {
          if (released || stopping || canceled) cleanup();
          else stopEndpoint = cleanup;
        }).catch(() => report('unavailable'));
      }
    }

    return {
      mimeType,
      cancel() {
        abortCapture();
      },
      async stop() {
        if (stopping || canceled || media.state === 'inactive') {
          throw new Error('Opus recording is no longer active');
        }
        stopping = true;
        stopEndpoint?.();
        return new Promise<Blob | null>((resolve, reject) => {
          media.onstop = () => {
            release();
            if (canceled || failed) {
              reject(new Error('Opus recording failed'));
              return;
            }
            if (total === 0 || total > maxRecordingBytes) {
              reject(new Error('Opus recording is empty or too long'));
              return;
            }
            resolve(send ? null : new Blob(chunks, { type: mimeType }));
          };
          media.stop();
        });
      },
    };
  } catch (error) {
    releaseMicrophone();
    throw error;
  }
}
