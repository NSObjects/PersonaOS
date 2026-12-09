import { describe, expect, it } from 'vitest';
import type { DemoSessionEvent } from '@/services/admin';
import { emptySessionProjection, projectSessionEvents } from './sessionProjection';
import { duration } from './trajectoryModel';

const start: DemoSessionEvent = { sequence: 1, turn: 1, type: 'turn_start', time_ms: 10, message: '你好' };
const trace: DemoSessionEvent = {
  sequence: 2, turn: 1, type: 'trace', time_ms: 20,
  trace: { id: 1, kind: 'model', name: 'LLM', phase: 'start', time_ms: 20 },
};
const end: DemoSessionEvent = {
  ...trace, sequence: 3, time_ms: 60,
  trace: { id: 1, kind: 'model', name: 'LLM', phase: 'end', time_ms: 60, output: '你好呀' },
};
const done: DemoSessionEvent = {
  sequence: 4, turn: 1, type: 'turn_done', time_ms: 61,
  reply: { device_type_id: 1, character_name: 'Demo', reply: '你好呀', memory_queued: false },
};

describe('session event projection', () => {
  it('inserts the recognized voice input once after capture starts', () => {
    const capture: DemoSessionEvent = { ...start, message: undefined };
    const input: DemoSessionEvent = { sequence: 3, turn: 1, type: 'turn_input', time_ms: 30, message: '你好' };
    const live = projectSessionEvents(emptySessionProjection(), { events: [capture, trace], gap: false });
    expect(live.messages).toHaveLength(0);
    const finished = projectSessionEvents(live, { events: [input, done], gap: false });
    expect(finished.messages.map((item) => item.content)).toEqual(['你好', '你好呀']);
    expect(projectSessionEvents(finished, { events: [input, done], gap: false }).messages).toHaveLength(2);
  });

  it('shows live start and merges replay without duplicate messages or records', () => {
    const live = projectSessionEvents(emptySessionProjection(), { events: [start, trace], gap: false });
    expect(live.activeTurn).toBe(1);
    expect(live.messages).toHaveLength(1);
    expect(live.records[0].end).toBeUndefined();
    const finished = projectSessionEvents(live, { events: [start, trace, end, done], gap: false });
    expect(finished.cursor).toBe(4);
    expect(finished.activeTurn).toBeUndefined();
    expect(finished.messages.map((item) => item.content)).toEqual(['你好', '你好呀']);
    expect(finished.records).toHaveLength(1);
    expect(duration(finished.records[0])).toBe(40);
  });

  it('updates one assistant bubble with cumulative previews and authoritative final reply', () => {
    const first: DemoSessionEvent = { sequence: 2, turn: 1, type: 'reply_preview', time_ms: 20, preview: '你' };
    const second: DemoSessionEvent = { ...first, sequence: 3, preview: '你好' };
    const live = projectSessionEvents(emptySessionProjection(), { events: [start, first, second], gap: false });
    expect(live.messages.map((item) => item.content)).toEqual(['你好', '你好']);
    expect(live.activeTurn).toBe(1);
    const completed = projectSessionEvents(live, { events: [second, done], gap: false });
    expect(completed.messages.map((item) => item.content)).toEqual(['你好', '你好呀']);
    expect(completed.activeTurn).toBeUndefined();
  });

  it('marks failed turns without fabricating a reply or completion time', () => {
    const failed = projectSessionEvents(emptySessionProjection(), {
      events: [start, trace, { sequence: 3, turn: 1, type: 'turn_error', time_ms: 30 }], gap: false,
    });
    expect(failed.failedTurn).toBe(1);
    expect(failed.messages).toHaveLength(1);
    expect(failed.records[0].interrupted).toBe(true);
    expect(duration(failed.records[0])).toBeUndefined();
  });

  it('preserves partial text but labels it incomplete on failure', () => {
    const preview: DemoSessionEvent = { sequence: 2, turn: 1, type: 'reply_preview', time_ms: 20, preview: '还没说完' };
    const failed = projectSessionEvents(emptySessionProjection(), {
      events: [start, preview, { sequence: 3, turn: 1, type: 'turn_error', time_ms: 30 }], gap: false,
    });
    expect(failed.messages[1].content).toBe('还没说完\n（回复未完成）');
    expect(failed.activeTurn).toBeUndefined();
  });

  it('flags missing history and keeps turn-local invocation IDs distinct', () => {
    const nextTrace: DemoSessionEvent = { ...trace, turn: 2, sequence: 8 };
    const snapshot = projectSessionEvents(emptySessionProjection(), { events: [trace, nextTrace], gap: true });
    expect(snapshot.incomplete).toBe(true);
    expect(snapshot.cursor).toBe(8);
    expect(snapshot.records.map((item) => item.key)).toEqual(['1:1', '2:1']);
    expect(snapshot.records[0].interrupted).toBe(true);
    expect(snapshot.activeTurn).toBe(2);
  });
});

describe('explicit greeting projection', () => {
  it('replays a greeting without fabricating a user message or model turn', () => {
    const greeting: DemoSessionEvent = { sequence: 1, turn: 0, type: 'greeting', time_ms: 1, message: '角色开场' };
    const first = projectSessionEvents(emptySessionProjection(), { events: [greeting], gap: false });
    expect(first.messages).toEqual([{ key: 'a-0', role: 'assistant', content: '角色开场' }]);
    expect(first.activeTurn).toBeUndefined();
    expect(first.records).toHaveLength(0);
    const next = projectSessionEvents(first, { events: [greeting, { ...start, sequence: 2 }], gap: false });
    expect(next.messages.map((item) => item.content)).toEqual(['角色开场', '你好']);
    expect(next.activeTurn).toBe(1);
  });
});
