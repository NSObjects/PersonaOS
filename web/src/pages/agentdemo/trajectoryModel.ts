import type { DemoExecutionEvent } from '@/services/admin';
import { DemoExecutionError } from '@/services/executionFailure';

export type ExecutionRecord = {
  key: string;
  turn: number;
  kind: string;
  name: string;
  start?: number;
  end?: number;
  firstOutput?: number;
  clock?: 'browser';
  input?: string;
  output?: string;
  error?: string;
  failure?: DemoExecutionEvent['failure'];
  usage?: DemoExecutionEvent['usage'];
  finishReason?: string;
  vision?: DemoExecutionEvent['vision'];
  controlDecision?: DemoExecutionEvent['control_decision'];
  interrupted?: boolean;
};

export function applyExecutionEvent(
  records: ExecutionRecord[], turn: number, event: DemoExecutionEvent, clock?: ExecutionRecord['clock'],
): ExecutionRecord[] {
  const key = `${turn}:${event.id}`;
  const index = records.findIndex((record) => record.key === key);
  const previous = records[index];
  const record: ExecutionRecord = {
    ...previous, key, turn, kind: event.kind, name: event.name, clock,
    ...(event.phase === 'start'
      ? { start: event.time_ms, input: event.input }
      : event.phase === 'first_output'
        ? { firstOutput: event.time_ms }
        : { end: event.time_ms, output: event.output, error: event.error, failure: event.failure, usage: event.usage, finishReason: event.finish_reason, vision: event.vision, controlDecision: event.control_decision }),
  };
  if (index < 0) return [...records, record];
  return records.map((item, i) => i === index ? record : item);
}

export function settleExecutionTurn(records: ExecutionRecord[], turn: number): ExecutionRecord[] {
  return records.map((record) => record.turn === turn && record.end === undefined
    ? { ...record, interrupted: true } : record);
}

export function duration(record: ExecutionRecord): number | undefined {
  return record.start !== undefined && record.end !== undefined && record.end >= record.start
    ? record.end - record.start : undefined;
}

export function firstOutputLatency(record: ExecutionRecord): number | undefined {
  return record.start !== undefined && record.firstOutput !== undefined && record.firstOutput >= record.start
    ? record.firstOutput - record.start : undefined;
}

// Browser stages use a monotonic local clock. They must not be placed on the
// server wall-clock overview, or described as provider-only latency.
export async function observeBrowserStage<T>(
  id: number, name: string, emit: (event: DemoExecutionEvent) => void, run: () => Promise<T>,
  detail?: { input?: string; output?: (result: T) => string },
): Promise<T> {
  const base = { id, kind: 'audio', name };
  emit({ ...base, phase: 'start', time_ms: Math.round(performance.now()), input: detail?.input });
  try {
    const result = await run();
    emit({ ...base, phase: 'end', time_ms: Math.round(performance.now()), output: detail?.output?.(result) });
    return result;
  } catch (error) {
    emit({ ...base, phase: 'end', time_ms: Math.round(performance.now()), error: error instanceof Error ? error.message.slice(0, 1024) : '请求未完成', failure: error instanceof DemoExecutionError ? error.failure : undefined });
    throw error;
  }
}

// A measured browser interval uses performance.now() for both endpoints.
export function reportBrowserInterval(
  id: number, name: string, emit: (event: DemoExecutionEvent) => void, start: number, end: number,
) {
  const base = { id, kind: 'audio', name };
  emit({ ...base, phase: 'start', time_ms: Math.round(start) });
  emit({ ...base, phase: 'end', time_ms: Math.round(end) });
}
