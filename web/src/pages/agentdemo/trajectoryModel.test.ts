import { describe, expect, it } from 'vitest';
import { applyExecutionEvent, duration, firstOutputLatency, observeBrowserStage, settleExecutionTurn } from './trajectoryModel';

describe('trajectory projection', () => {
  it('preserves camera metrics on a redacted device event', () => {
    const start = { id: 3, kind: 'vision', name: 'get_current_view', phase: 'start' as const, time_ms: 10 };
    const vision = { provider: 'openai' as const, outcome: 'ok' as const, cache_hit: false, width: 320, height: 240, bytes: 9000, age_ms: 250 };
    const rows = applyExecutionEvent([], 1, start);
    const [done] = applyExecutionEvent(rows, 1, { ...start, phase: 'end', time_ms: 25, vision });
    expect(done.vision).toEqual(vision);
    expect(done.output).toBeUndefined();
  });

  it('joins start and end by turn and invocation, not name', () => {
    const start = { id: 1, kind: 'model', name: 'LLM', phase: 'start' as const, time_ms: 100 };
    const first = applyExecutionEvent([], 1, start);
    const second = applyExecutionEvent(first, 2, { ...start, time_ms: 120 });
    const done = applyExecutionEvent(second, 1, { ...start, phase: 'end', time_ms: 150 });
    expect(done).toHaveLength(2);
    expect(duration(done[0])).toBe(50);
    expect(duration(done[1])).toBeUndefined();
    expect(settleExecutionTurn(done, 2)[1].interrupted).toBe(true);
  });

  it('updates a live invocation with its first output without ending it', () => {
    const start = { id: 2, kind: 'model', name: 'LLM', phase: 'start' as const, time_ms: 100 };
    const rows = applyExecutionEvent([], 1, start);
    const partial = applyExecutionEvent(rows, 1, { ...start, phase: 'first_output', time_ms: 125 });
    expect(partial).toHaveLength(1);
    expect(firstOutputLatency(partial[0])).toBe(25);
    expect(duration(partial[0])).toBeUndefined();
    expect(firstOutputLatency(applyExecutionEvent(partial, 1, { ...start, phase: 'end', time_ms: 160 })[0])).toBe(25);
  });

  it('preserves model diagnostics through the streaming lifecycle', () => {
    const start = { id: 3, kind: 'model', name: 'LLM', phase: 'start' as const, time_ms: 100, input: 'Configured reasoning.effort: none\nTools: get_weather' };
    const rows = applyExecutionEvent([], 1, start);
    const partial = applyExecutionEvent(rows, 1, { ...start, phase: 'first_output', time_ms: 125 });
    const done = applyExecutionEvent(partial, 1, {
      ...start, phase: 'end', time_ms: 160, finish_reason: 'tool_calls',
      usage: { prompt_tokens: 100, completion_tokens: 20, total_tokens: 120, completion_token_details: { reasoning_tokens: 8 } },
    });
    expect(done[0]).toMatchObject({ input: start.input, finishReason: 'tool_calls', usage: { completion_token_details: { reasoning_tokens: 8 } } });
  });

  it('keeps browser measurement separate and marks failure', async () => {
    let records: Parameters<typeof applyExecutionEvent>[0] = [];
    await expect(observeBrowserStage(-1, 'ASR', (event) => {
      records = applyExecutionEvent(records, 1, event, 'browser');
    }, async () => { throw new Error('provider unavailable'); })).rejects.toThrow();
    expect(records).toHaveLength(1);
    expect(records[0].clock).toBe('browser');
    expect(records[0].error).toBe('provider unavailable');
    expect(duration(records[0])).toBeGreaterThanOrEqual(0);
  });

  it('retains audio request details and actual ASR transcript', async () => {
    let records: Parameters<typeof applyExecutionEvent>[0] = [];
    const text = await observeBrowserStage(-1, 'ASR', (event) => {
      records = applyExecutionEvent(records, 1, event, 'browser');
    }, async () => '你好，我过关了！', {
      input: 'WebSocket\naudio/webm;codecs=opus',
      output: (result) => result,
    });
    expect(records[0]).toMatchObject({
      clock: 'browser', input: 'WebSocket\naudio/webm;codecs=opus', output: text,
    });
  });

  it('retains control decisions independently of device acknowledgements', () => {
    const start = { id: 1, kind: 'device_skill', name: 'Device control dispatch', phase: 'start' as const, time_ms: 100 };
    const rows = applyExecutionEvent([], 1, start);
    const decision = { kind: 'action', reference: 'action:wave', outcome: 'duplicate_ignored' } as const;
    const done = applyExecutionEvent(rows, 1, { ...start, phase: 'end', time_ms: 110, control_decision: decision });
    expect(done[0].controlDecision).toEqual(decision);
    expect(duration(done[0])).toBe(10);
  });

  it('does not invent timing if a start frame is missing', () => {
    const rows = applyExecutionEvent([], 1, { id: 1, kind: 'tool', name: 'query', phase: 'end', time_ms: 200 });
    expect(duration(rows[0])).toBeUndefined();
  });
});
