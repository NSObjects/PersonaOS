import { Bubble, Sender } from '@ant-design/x';
import { PageContainer } from '@ant-design/pro-components';
import { useLocation } from '@umijs/max';
import { Alert, Button, Card, Empty, Select, Space, Spin, Switch, Tag, Tabs, Typography, message } from 'antd';
import React, { useEffect, useRef, useState } from 'react';

import {
  type ActiveDeviceConfig, type DeviceType, type DemoASRSession, type DemoSpeechPerception, type DemoExecutionEvent, type DemoRuntimeStatus,
  getActiveDeviceConfig, getDemoRuntimeStatus, initializeDemoSession, interruptDemoSession, listDeviceTypes,
  openDemoASR, recognizeDemoSpeech, streamCharacterSpeech, synthesizeDemoSpeech,
} from '@/services/admin';
import { DemoExecutionError } from '@/services/executionFailure';
import { startHandsFreeMicrophone } from '@/utils/handsFreeMicrophone';
import { type OpusOutputTiming, type OpusPlayback, startOpusPlayback } from '@/utils/opusPlayback';
import type { SpeechEndTiming } from '@/utils/sileroVad';
import { type EndpointStatus, type RecordingSession, startOpusRecording } from '@/utils/voiceRecorder';
import MemoryPanel from './agentdemo/MemoryPanel';
import SessionObserver from './agentdemo/SessionObserver';
import { markReplyIncomplete, type SessionMessage, upsertReply } from './agentdemo/sessionProjection';
import Trajectory from './agentdemo/Trajectory';
import { applyExecutionEvent, type ExecutionRecord, observeBrowserStage, reportBrowserInterval, settleExecutionTurn } from './agentdemo/trajectoryModel';

const bubbleRoles = {
  user: { placement: 'end' as const },
  assistant: { placement: 'start' as const },
};

// The Demo chat deliberately uses the existing admin login and confirmed
// device-type configuration. It is not an unauthenticated device interface.
const AgentChat: React.FC<{ initialDeviceId?: number }> = ({ initialDeviceId }) => {
  const [deviceTypes, setDeviceTypes] = useState<DeviceType[]>([]);
  const [deviceTypeId, setDeviceTypeId] = useState<number>();
  const [config, setConfig] = useState<ActiveDeviceConfig>();
  const [loadingConfig, setLoadingConfig] = useState(false);
  const [configError, setConfigError] = useState(false);
  const [sessionGeneration, setSessionGeneration] = useState(0);
  const [runtimeStatus, setRuntimeStatus] = useState<DemoRuntimeStatus>();
  const [statusError, setStatusError] = useState(false);
  const [history, setHistory] = useState<SessionMessage[]>([]);
  const [greetingInitialized, setGreetingInitialized] = useState(false);
  const [records, setRecords] = useState<ExecutionRecord[]>([]);
  const [incomplete, setIncomplete] = useState(false);
  const [view, setView] = useState('chat');
  const [value, setValue] = useState('');
  const [sending, setSending] = useState(false);
  const [remember, setRemember] = useState(false);
  const [memoryOpen, setMemoryOpen] = useState(false);
  const conversationSession = useRef('');
  const pending = useRef<AbortController | null>(null);
  const activeChat = useRef<AbortController | null>(null);
  const interruptRequest = useRef<AbortController | null>(null);
  const [interrupting, setInterrupting] = useState(false);
  const interruptAckPending = useRef(false);
  const [awaitingInterruptAck, setAwaitingInterruptAck] = useState(false);
  const audioElement = useRef<HTMLAudioElement | null>(null);
  const nextTurnID = useRef(0);
  const [recording, setRecording] = useState(false);
  const [autoEndpoint, setAutoEndpoint] = useState(true);
  const [endpointStatus, setEndpointStatus] = useState<EndpointStatus>();
  const [audioURL, setAudioURL] = useState('');
  const recorder = useRef<RecordingSession | null>(null);
  const liveASR = useRef<DemoASRSession | null>(null);
  const captureRequest = useRef<AbortController | null>(null);
  const recordingTimer = useRef<number | null>(null);
  const lastAudioURL = useRef('');
  const playback = useRef<OpusPlayback | null>(null);
  const [playing, setPlaying] = useState(false);
  const [handsFree, setHandsFree] = useState<'off' | 'loading' | 'ready'>('off');
  const listenerRequest = useRef<AbortController | null>(null);
  const speechEnd = useRef<SpeechEndTiming | undefined>(undefined);
  const captureStarted = useRef<number | undefined>(undefined);
  const speechHandlers = useRef<{ start: (stream: MediaStream) => void; end: (timing: SpeechEndTiming) => void } | null>(null);

  useEffect(() => () => {
    listenerRequest.current?.abort();
    listenerRequest.current = null;
    captureRequest.current?.abort();
    liveASR.current?.cancel();
    playback.current?.cancel();
    recorder.current?.cancel();
    pending.current?.abort();
    interruptRequest.current?.abort();
    if (recordingTimer.current !== null) window.clearTimeout(recordingTimer.current);
    if (lastAudioURL.current) URL.revokeObjectURL(lastAudioURL.current);
  }, []);

  useEffect(() => {
    void listDeviceTypes().then((items) => {
      setDeviceTypes(items);
      if (initialDeviceId !== undefined) {
        if (items.some((item) => item.id === initialDeviceId)) setDeviceTypeId(initialDeviceId);
        else message.error('指定设备类型不存在或无访问权限');
      } else if (items.length > 0) setDeviceTypeId(items[0].id);
    }).catch(() => message.error('获取设备类型失败'));
  }, [initialDeviceId]);

  const refreshStatus = () => {
    setStatusError(false);
    void getDemoRuntimeStatus().then(setRuntimeStatus).catch(() => { setRuntimeStatus(undefined); setStatusError(true); });
  };

  useEffect(() => { refreshStatus(); }, []);
  useEffect(() => { setRemember(false); }, [deviceTypeId]);

  useEffect(() => {
    listenerRequest.current?.abort();
    listenerRequest.current = null;
    setHandsFree('off');
    speechEnd.current = undefined;
    captureRequest.current?.abort();
    captureRequest.current = null;
    liveASR.current?.cancel();
    liveASR.current = null;
    playback.current?.cancel();
    playback.current = null;
    setPlaying(false);
    pending.current?.abort();
    pending.current = null;
    activeChat.current = null;
    interruptRequest.current?.abort();
    interruptRequest.current = null;
    interruptAckPending.current = false;
    setAwaitingInterruptAck(false);
    setInterrupting(false);
    recorder.current?.cancel();
    recorder.current = null;
    if (recordingTimer.current !== null) window.clearTimeout(recordingTimer.current);
    recordingTimer.current = null;
    setRecording(false);
    setEndpointStatus(undefined);
    if (lastAudioURL.current) URL.revokeObjectURL(lastAudioURL.current);
    lastAudioURL.current = '';
    setAudioURL('');
    setSending(false);
    setConfig(undefined);
    setHistory([]);
    setGreetingInitialized(false);
    setRecords([]);
    setIncomplete(false);
    setValue('');
    setConfigError(false);
    setMemoryOpen(false);
    nextTurnID.current = 0;
    setView('chat');
    conversationSession.current = crypto.randomUUID();
    if (!deviceTypeId) return;
    let active = true;
    setLoadingConfig(true);
    void getActiveDeviceConfig(deviceTypeId)
      .then((current) => { if (active) setConfig(current); })
      .catch((error) => {
        if (active) {
          setConfig(undefined);
          setConfigError(error?.response?.status !== 404);
        }
      })
      .finally(() => { if (active) setLoadingConfig(false); });
    return () => { active = false; };
  }, [deviceTypeId, sessionGeneration]);

  const recordBrowserEvent = (turn: number, controller: AbortController, event: DemoExecutionEvent) => {
    if (pending.current === controller) {
      setRecords((current) => applyExecutionEvent(current, turn, event, 'browser'));
    }
  };

  const completeTurn = async (input: string, speak: boolean, controller: AbortController, turn: number, perception?: DemoSpeechPerception[], live?: DemoASRSession) => {
    const content = input.trim();
    if ((!content && !live?.finishVoice) || !deviceTypeId || !config || controller.signal.aborted) return;
    const onTranscript = (text: string) => {
      if (!controller.signal.aborted) setHistory((current) => [...current, { key: `u-${turn}`, role: 'user', content: text }]);
    };
    if (content) onTranscript(content);
    setValue('');
    const player = speak ? playback.current : null;
    const replyStarted = performance.now();
    let firstAudioMs: number | undefined;
    const emit = (event: DemoExecutionEvent) => recordBrowserEvent(turn, controller, event);
    const onFirstOutput = ({ decodedMs, estimatedOutputMs }: OpusOutputTiming) => {
      if (firstAudioMs === undefined || controller.signal.aborted) return;
      reportBrowserInterval(-7, '音频解码首帧（浏览器）', emit, firstAudioMs, decodedMs);
      if (estimatedOutputMs !== undefined && estimatedOutputMs >= decodedMs) {
        reportBrowserInterval(-8, '音频输出估计（浏览器）', emit, decodedMs, estimatedOutputMs);
      }
    };
    activeChat.current = controller;
    const onAudio = (chunk: Uint8Array) => {
        if (controller.signal.aborted || !player) return;
        if (firstAudioMs === undefined) {
          firstAudioMs = performance.now();
          reportBrowserInterval(-6, '回复音频首包（浏览器）', emit, replyStarted, firstAudioMs);
        }
        player.append(chunk, onFirstOutput);
    };
    const trajectory = {
        voice: Boolean(player),
        onEvent: (event: DemoExecutionEvent) => {
          if (!controller.signal.aborted) setRecords((current) => applyExecutionEvent(current, turn, event));
        },
        onPreview: (text: string) => {
          if (!controller.signal.aborted) setHistory((current) => upsertReply(current, turn, text));
        },
        onGap: () => { if (!controller.signal.aborted) setIncomplete(true); },
    };
    const execution = live?.finishVoice
      ? live.finishVoice({ ...trajectory, onTranscript, onAudio })
      : streamCharacterSpeech(deviceTypeId, content, [], onAudio, controller.signal, remember, conversationSession.current, trajectory, perception);
    const response = await execution.catch((error) => {
        if (pending.current === controller) setHistory((current) => markReplyIncomplete(current, turn));
        throw error;
      }).finally(() => {
        if (activeChat.current === controller) activeChat.current = null;
        if (!controller.signal.aborted || pending.current === controller) {
          setRecords((current) => settleExecutionTurn(current, turn));
        }
      });
    if (controller.signal.aborted) return;
    setHistory((current) => upsertReply(current, turn, response.reply));
    if (player) await player.finish();
    if (controller.signal.aborted) return;
    if (remember && !response.memory_queued) {
      message.warning('当前记忆队列繁忙，本轮对话未进入长期记忆');
    }
    if (speak && config.voice && !player) {
      // Voice comes from the server-side applied configuration, never the browser.
      const spokenAudio = await observeBrowserStage(-2, '批量 TTS 请求（浏览器）',
        (event) => recordBrowserEvent(turn, controller, event),
        () => synthesizeDemoSpeech(deviceTypeId, response.reply, controller.signal), {
          input: `Provider: ${config.voice.provider}\nVoice: ${config.voice.reference}\nText:\n${response.reply}`,
          output: (audio) => `Audio format: ${audio.type}\nAudio bytes: ${audio.size}`,
        });
      if (controller.signal.aborted) return;
      const url = URL.createObjectURL(spokenAudio);
      if (lastAudioURL.current) URL.revokeObjectURL(lastAudioURL.current);
      lastAudioURL.current = url;
      setAudioURL(url);
    }
  };

  const runBusy = async (work: (controller: AbortController) => Promise<void>) => {
    if (pending.current || interruptRequest.current || interruptAckPending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setSending(true);
    try {
      await work(controller);
    } catch (error) {
      if (pending.current === controller) {
        playback.current?.cancel();
        playback.current = null;
        setPlaying(false);
      }
      if (!controller.signal.aborted) {
        const detail = error instanceof Error ? error.message : '未知错误';
        if (error instanceof DemoExecutionError && error.failure?.code === 'no_speech') {
          message.warning('没有识别到有效语音，请确认麦克风后重新说一次（详情见执行轨迹）');
        } else {
          message.error(`语音或对话请求失败：${detail}`);
        }
      }
    } finally {
      if (pending.current === controller) {
        pending.current = null;
        setSending(false);
      }
    }
  };

  const openGreeting = async () => {
    if (!deviceTypeId || !config || greetingInitialized || history.length || recorder.current || captureRequest.current || listenerRequest.current) return;
    await runBusy(async (controller) => {
      const sessionID = conversationSession.current;
      const result = await initializeDemoSession(sessionID, deviceTypeId, controller.signal);
      if (controller.signal.aborted || conversationSession.current !== sessionID) return;
      setGreetingInitialized(true);
      if (result.greeting) setHistory((current) => upsertReply(current, 0, result.greeting));
      else message.info('当前已生效角色未配置开场语');
    });
  };

  const send = async (text: string) => {
    if (!text.trim() || text.length > 2000 || !config || recorder.current || captureRequest.current || interruptRequest.current || listenerRequest.current) return;
    await runBusy((controller) => completeTurn(text, false, controller, ++nextTurnID.current));
  };

  const stopRecording = async () => {
    const session = recorder.current;
    if (!session) return;
    // A concurrent stop request must not orphan a recording when runBusy
    // declines to start the next turn.
    if (pending.current || interruptRequest.current || interruptAckPending.current) {
      session.cancel();
      liveASR.current?.cancel();
      liveASR.current = null;
      playback.current?.cancel();
      playback.current = null;
    }
    recorder.current = null;
    if (recordingTimer.current !== null) window.clearTimeout(recordingTimer.current);
    recordingTimer.current = null;
    setRecording(false);
    setEndpointStatus(undefined);
    const endpoint = speechEnd.current;
    speechEnd.current = undefined;
    const start = captureStarted.current;
    captureStarted.current = undefined;
    const stopped = performance.now();
    await runBusy(async (controller) => {
      const turn = ++nextTurnID.current;
      const emit = (event: DemoExecutionEvent) => recordBrowserEvent(turn, controller, event);
      if (endpoint?.lastSpeechFrameMs !== undefined) {
        reportBrowserInterval(-3, 'VAD 结束判定（浏览器）', emit, endpoint.lastSpeechFrameMs, endpoint.endpointMs);
      }
      if (start !== undefined) reportBrowserInterval(-4, '语音采集窗口（浏览器）', emit, start, stopped);
      const live = liveASR.current;
      const cancel = () => live?.cancel();
      controller.signal.addEventListener('abort', cancel, { once: true });
      try {
        const opus = await observeBrowserStage(-5, '录音收尾（浏览器）', emit,
          () => session.stop().catch((error) => { throw live?.failure() ?? error; }));
        if (live?.finishVoice) {
          await completeTurn('', true, controller, turn, undefined, live);
          return;
        }
        const transcript = await observeBrowserStage(-1, 'ASR 结束等待（浏览器）', emit, async () => {
          const result = live ? await live.finish()
            : opus ? await recognizeDemoSpeech(opus, controller.signal) : undefined;
          if (!result?.text) throw new Error('Missing transcript');
          return result;
        }, {
            input: `Audio format: ${session.mimeType}\nTransport: ${live ? 'WebSocket (streaming)' : 'HTTP (batch)'}`,
            output: (result) => result.perception?.length
              ? `${result.text}\n语音感知：${JSON.stringify(result.perception)}` : result.text,
          });
        await completeTurn(transcript.text, true, controller, turn, transcript.perception);
      } finally {
        controller.signal.removeEventListener('abort', cancel);
        live?.cancel();
        if (liveASR.current === live) liveASR.current = null;
      }
    });
  };

  const startRecording = async (shared?: MediaStream) => {
    if (!config || recorder.current || captureRequest.current || interruptRequest.current) return;
    if (!shared && (pending.current || interruptAckPending.current || listenerRequest.current)) return;
    const controller = new AbortController();
    captureRequest.current = controller;
    setEndpointStatus(undefined);
    speechEnd.current = undefined;
    captureStarted.current = performance.now();
    // Stop old playback synchronously, but let the recorder buffer new speech
    // while the previous Agent execution is being released.
    const ack = shared ? interruptReply() : Promise.resolve(true);
    // A hands-free turn already owns a live input. Count setup time against
    // the same capture budget instead of recording indefinitely during ASR setup.
    if (shared) {
      recordingTimer.current = window.setTimeout(() => {
        if (captureRequest.current === controller) {
          controller.abort();
          message.warning('语音连接超时，请重新说话');
        } else if (recorder.current) {
          void stopRecording();
        }
      }, 14500);
    }
    const setupStarted = Math.round(performance.now());
    let stage = '麦克风录音';
    try {
      playback.current?.cancel();
      playback.current = null;
      setPlaying(false);
      if (lastAudioURL.current) URL.revokeObjectURL(lastAudioURL.current);
      lastAudioURL.current = '';
      setAudioURL('');
      const session = await startOpusRecording(controller.signal, async (mime) => {
        stage = '上一轮对话释放';
        if (!await ack || controller.signal.aborted) throw new Error('Previous turn not released');
        if (config.voice?.provider === 'aliyun' || config.voice?.provider === 'volcengine' || config.voice?.provider === 'volcengine_seed3_clone') {
          stage = 'Opus 播放初始化';
          const player = await startOpusPlayback((active) => {
            if (playback.current === player) setPlaying(active);
          });
          if (controller.signal.aborted) {
            player.cancel();
            throw new Error('Recording canceled');
          }
          playback.current = player;
        }
        stage = 'ASR WebSocket 连接';
        const live = await openDemoASR(mime, controller.signal, playback.current && deviceTypeId ? {
          deviceTypeId, sessionId: conversationSession.current, remember,
        } : undefined);
        if (controller.signal.aborted) {
          live?.cancel();
          throw new Error('Recording canceled');
        }
        liveASR.current = live;
        return live ? (chunk) => live.send(chunk) : undefined;
      }, !shared && autoEndpoint ? (timing) => {
        speechEnd.current = timing;
        void stopRecording();
      } : undefined, shared, (status) => {
        if (!controller.signal.aborted) setEndpointStatus(status);
      });
      if (controller.signal.aborted || captureRequest.current !== controller || pending.current) {
        session.cancel();
        if (captureRequest.current === controller) {
          liveASR.current?.cancel();
          liveASR.current = null;
        }
        return;
      }
      recorder.current = session;
      setRecording(true);
      if (!shared) recordingTimer.current = window.setTimeout(() => { void stopRecording(); }, 14500);
    } catch (error) {
      const cause = liveASR.current?.failure() ?? error;
      if (captureRequest.current === controller) {
        if (!controller.signal.aborted) {
          const turn = ++nextTurnID.current;
          const setupEnded = Math.round(performance.now());
          const base = { id: -1, kind: 'audio', name: '语音采集初始化（浏览器）' };
          setRecords((current) => applyExecutionEvent(
            applyExecutionEvent(current, turn, { ...base, phase: 'start', time_ms: setupStarted, input: stage }, 'browser'),
            turn, {
              ...base, phase: 'end', time_ms: setupEnded,
              error: cause instanceof Error ? cause.message.slice(0, 1024) : '语音初始化失败',
              failure: cause instanceof DemoExecutionError ? cause.failure : undefined,
            }, 'browser',
          ));
        }
        liveASR.current?.cancel();
        liveASR.current = null;
        playback.current?.cancel();
        playback.current = null;
      }
      if (!controller.signal.aborted) {
        setEndpointStatus(undefined);
        const detail = cause instanceof Error ? cause.message : '未知错误';
        message.error(`${stage}失败：${detail}`);
      }
    } finally {
      if (captureRequest.current === controller) {
        captureRequest.current = null;
        if (!recorder.current && recordingTimer.current !== null) {
          window.clearTimeout(recordingTimer.current);
          recordingTimer.current = null;
        }
        if (shared && speechEnd.current && recorder.current) void stopRecording();
      }
    }
  };

  const interruptReply = async (): Promise<boolean> => {
    if (interruptRequest.current) return false;
    const controller = new AbortController();
    interruptRequest.current = controller;
    setInterrupting(true);
    const old = pending.current;
    const sessionID = conversationSession.current;
    if (activeChat.current !== null) {
      interruptAckPending.current = true;
      setAwaitingInterruptAck(true);
    }
    playback.current?.cancel();
    playback.current = null;
    audioElement.current?.pause();
    if (lastAudioURL.current) URL.revokeObjectURL(lastAudioURL.current);
    lastAudioURL.current = '';
    setAudioURL('');
    setPlaying(false);
    old?.abort();
    try {
      if (interruptAckPending.current) await interruptDemoSession(sessionID, controller.signal);
      if (controller.signal.aborted || conversationSession.current !== sessionID) return false;
      interruptAckPending.current = false;
      setAwaitingInterruptAck(false);
      if (old && pending.current === old) {
        pending.current = null;
        setSending(false);
      }
      return true;
    } catch {
      if (!controller.signal.aborted) message.warning('语音已停止，服务端仍在结束本轮，请重试');
      return false;
    } finally {
      if (interruptRequest.current === controller) {
        interruptRequest.current = null;
        setInterrupting(false);
      }
    }
  };

  const disableHandsFree = () => {
    listenerRequest.current?.abort();
    listenerRequest.current = null;
    setHandsFree('off');
    speechEnd.current = undefined;
    if (captureRequest.current || recorder.current) {
      captureRequest.current?.abort();
      captureRequest.current = null;
      recorder.current?.cancel();
      recorder.current = null;
      liveASR.current?.cancel();
      liveASR.current = null;
      playback.current?.cancel();
      playback.current = null;
      if (recordingTimer.current !== null) window.clearTimeout(recordingTimer.current);
      recordingTimer.current = null;
      setRecording(false);
    }
  };

  // Keep the persistent detector callbacks bound to the latest React state.
  useEffect(() => {
    speechHandlers.current = {
      start: (stream) => {
        if (!listenerRequest.current) return;
        if (captureRequest.current || recorder.current) {
          speechEnd.current = undefined;
          return;
        }
        void startRecording(stream);
      },
      end: (timing) => {
        if (!listenerRequest.current) return;
        speechEnd.current = timing;
        if (recorder.current) void stopRecording();
      },
    };
  });

  const enableHandsFree = async () => {
    if (!config || listenerRequest.current || captureRequest.current || recorder.current || pending.current || interruptRequest.current || interruptAckPending.current) return;
    const controller = new AbortController();
    listenerRequest.current = controller;
    setHandsFree('loading');
    try {
      await startHandsFreeMicrophone(controller.signal, {
        onReady: () => {
          if (listenerRequest.current === controller) setHandsFree('ready');
        },
        onStart: (stream) => {
          if (listenerRequest.current === controller) speechHandlers.current?.start(stream);
        },
        onEnd: (timing) => {
          if (listenerRequest.current === controller) speechHandlers.current?.end(timing);
        },
      });
    } catch {
      if (listenerRequest.current === controller) {
        disableHandsFree();
        message.error('持续监听不可用，请检查麦克风权限或使用按键录音');
      }
    }
  };

  const captureOrInterrupt = async () => {
    if (listenerRequest.current) return;
    if (recorder.current) {
      await stopRecording();
      return;
    }
    if (pending.current || playing || lastAudioURL.current || interruptAckPending.current) {
      if (!await interruptReply()) return;
    }
    await startRecording();
  };

  return (
    <PageContainer title="AI 角色对话">
      <Card style={{ maxWidth: 1440, margin: '0 auto' }}>
        <Space wrap style={{ width: '100%', marginBottom: 16 }}>
          <Typography.Text strong>设备类型</Typography.Text>
          <Select<number> placeholder="选择后台配置的设备类型"
            style={{ width: 260 }} value={deviceTypeId}
            onChange={(id) => { listenerRequest.current?.abort(); listenerRequest.current = null; captureRequest.current?.abort(); setDeviceTypeId(id); }}
            options={deviceTypes.map((item) => ({
              value: item.id, label: `${item.name} (${item.code})`,
            }))} />
          {config && <Tag color="success">已应用 · {config.character.name} · V{config.version}</Tag>}
          <Button disabled={!config || sending || recording || playing} onClick={() => setSessionGeneration((current) => current + 1)}>新建会话</Button>
          <Button disabled={!config || greetingInitialized || history.length > 0 || sending || recording || playing || handsFree !== 'off' || interrupting || awaitingInterruptAck}
            onClick={() => { void openGreeting(); }}>角色开场</Button>
          {history.length > 0 && <Button href={`/agent-demo?observe=${encodeURIComponent(conversationSession.current)}`} target="_blank" rel="noopener noreferrer">打开观测窗口</Button>}
          <Space size="small">
            <Switch checked={remember} disabled={sending || recording || !config}
              onChange={setRemember} aria-label="启用偏好记忆" />
            <Typography.Text type="secondary">偏好记忆（主动开启，仅供 Demo）</Typography.Text>
            <Button size="small" disabled={!config || sending || recording || playing} onClick={() => setMemoryOpen(true)}>查看记忆</Button>
          </Space>
        </Space>
        <Space wrap size="small" style={{ marginBottom: 16 }}>
          <Typography.Text type="secondary">服务配置</Typography.Text>
          {runtimeStatus ? (
            <>
              {[
                { name: 'LLM', configured: runtimeStatus.llm },
                { name: 'ASR', configured: runtimeStatus.asr },
                { name: 'TTS', configured: Boolean(config?.voice && runtimeStatus.tts[config.voice.provider]) },
                { name: 'RAG（Redis / Embedding）', configured: runtimeStatus.knowledge },
              ].map((item) => <Tag key={item.name} color={item.configured ? 'success' : 'default'}>{item.name} · {item.configured ? '已配置' : '未配置'}</Tag>)}
              <Typography.Text type="secondary">配置状态不代表云端连通性</Typography.Text>
            </>
          ) : <Typography.Text type={statusError ? 'warning' : 'secondary'}>{statusError ? '状态读取失败' : '读取中'}</Typography.Text>}
          <Button size="small" type="link" onClick={refreshStatus}>刷新</Button>
        </Space>
        <Spin spinning={loadingConfig}>
          {deviceTypes.length === 0 && (
            <Empty description="请先在后台创建角色、设备类型，并应用配置" />
          )}
          {deviceTypeId && !loadingConfig && !config && (
            <Alert type="warning" showIcon
              message={configError ? "生效配置读取失败" : "该设备类型还没有生效配置"}
              description={configError ? "请检查服务端与当前角色权限。" : "请在设备类型页面保存能力草稿，再点击「应用配置」。"}
              action={<Button size="small" href="/device-types">前往设备类型</Button>} />
          )}
          <Tabs activeKey={view} onChange={setView} items={[{ key: 'chat', label: '对话' }, { key: 'trajectory', label: '执行轨迹' }]} />
          <div style={{ minHeight: 460, display: 'flex', flexDirection: 'column', gap: 12 }}>
            {view === 'trajectory' && <Trajectory records={records} messages={history} incomplete={incomplete} />}
            <div style={{ flex: 1, minHeight: 0, maxHeight: 460, overflow: 'auto', display: view === 'chat' ? undefined : 'none' }}>
              {history.length > 0 ? (
                <Bubble.List items={history} role={bubbleRoles} />
              ) : (
                <Empty style={{ paddingTop: 90 }}
                  description={config ? `可以开始和「${config.character.name}」对话` : '选择已应用配置的设备类型'} />
              )}
            </div>
            <Space wrap>
              <Button type={recording ? 'primary' : 'default'} danger={recording}
                disabled={!config || handsFree !== 'off' || interrupting || (!recording && (runtimeStatus?.asr === false || runtimeStatus?.llm === false))}
                onClick={() => { void captureOrInterrupt(); }}>
                {recording ? '结束录音并发送' : sending || playing || awaitingInterruptAck ? '打断并录音' : '按键录音'}
              </Button>
              {(sending || playing || audioURL || awaitingInterruptAck) && <Button loading={interrupting} onClick={() => { void interruptReply(); }}>{awaitingInterruptAck ? '重试停止回复' : '停止回复'}</Button>}
              <Space size="small">
                <Switch checked={handsFree !== 'off'} disabled={handsFree === 'off' && (!config || recording || sending || playing || interrupting || awaitingInterruptAck || runtimeStatus?.asr === false || runtimeStatus?.llm === false)}
                  onChange={(enabled) => { if (enabled) void enableHandsFree(); else disableHandsFree(); }} aria-label="持续语音对话" />
                <Typography.Text type="secondary">持续语音对话</Typography.Text>
                {handsFree !== 'off' && <Tag>{handsFree === 'loading' ? '监听初始化中' : recording ? '正在听你说话' : '持续监听中'}</Tag>}
              </Space>
              <Space size="small">
                <Switch checked={autoEndpoint} disabled={handsFree !== 'off' || recording || sending} onChange={setAutoEndpoint} aria-label="自动结束录音" />
                <Typography.Text type="secondary">静音自动发送（700ms）</Typography.Text>
              </Space>
              {recording && <Typography.Text type="secondary">录音中（最多 15 秒）</Typography.Text>}
              {recording && endpointStatus && (
                <Tag color={endpointStatus === 'ready' ? 'success' : endpointStatus === 'unavailable' ? 'warning' : 'default'}>
                  {endpointStatus === 'ready' ? 'Silero VAD 就绪' : endpointStatus === 'loading' ? 'Silero VAD 加载中' : 'VAD 不可用，请手动结束录音'}
                </Tag>
              )}
              {/* biome-ignore lint/a11y/useMediaCaption: The exact spoken response is already visible in the conversation bubble. */}
              {audioURL && <audio ref={audioElement} src={audioURL} controls autoPlay aria-label="角色语音回复" />}
            </Space>
            <Sender placeholder="对角色说点什么…" value={value}
              onChange={setValue} loading={sending}
              disabled={!config || handsFree !== 'off' || loadingConfig || recording || interrupting || awaitingInterruptAck || runtimeStatus?.llm === false}
              onSubmit={(text) => { void send(text); }}
              onCancel={() => { void interruptReply(); }}
              autoSize={{ minRows: 2, maxRows: 4 }} />
          </div>
        </Spin>
      </Card>
      {memoryOpen && deviceTypeId && <MemoryPanel key={deviceTypeId} deviceId={deviceTypeId} onClose={() => setMemoryOpen(false)} />}
    </PageContainer>
  );
};

const AgentDemo: React.FC = () => {
  const { search } = useLocation();
  const params = new URLSearchParams(search);
  const observe = params.get('observe');
  const requestedDevice = Number(params.get('device_type_id'));
  const initialDeviceId = Number.isSafeInteger(requestedDevice) && requestedDevice > 0 ? requestedDevice : undefined;
  if (!observe) return <AgentChat key={initialDeviceId ?? 'default'} initialDeviceId={initialDeviceId} />;
  return (
    <PageContainer title="AI 角色对话">
      <Card style={{ maxWidth: 1440, margin: '0 auto' }}>
        <SessionObserver key={observe} sessionId={observe} />
      </Card>
    </PageContainer>
  );
};

export default AgentDemo;
