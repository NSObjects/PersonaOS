export type DemoExecutionFailure = {
  request_id: string;
  stage: string;
  code: string;
  provider?: string;
  operation?: string;
  remote_code?: string;
  http_status?: number;
  message: string;
  asr?: Record<string, string | number>;
};

export class DemoExecutionError extends Error {
  constructor(message: string, readonly failure?: DemoExecutionFailure) {
    super(message);
    this.name = 'DemoExecutionError';
  }
}

function safeASRDiagnostics(value: unknown): DemoExecutionFailure['asr'] {
  if (!value || typeof value !== 'object') return undefined;
  const data = value as Record<string, unknown>;
  const result: Record<string, string | number> = {};
  for (const key of ['model', 'resource_id', 'protocol']) {
    const item = data[key];
    if (typeof item === 'string' && /^[a-zA-Z0-9_.-]{1,64}$/.test(item)) result[key] = item;
  }
  for (const key of ['sample_rate', 'channels', 'upload_bytes', 'ogg_bytes', 'ogg_pages', 'opus_granule_ms', 'events', 'partial_events', 'final_events', 'nonempty_events']) {
    const item = data[key];
    if (typeof item === 'number' && Number.isSafeInteger(item) && item >= 0) result[key] = item;
  }
  return result;
}

export function demoExecutionError(value: unknown, fallback: string): Error {
  if (!value || typeof value !== 'object') return new Error(fallback);
  const fields = value as Record<string, unknown>;
  const safe = (key: string) => typeof fields[key] === 'string' && /^[a-zA-Z0-9_.-]{1,64}$/.test(fields[key] as string)
    ? fields[key] as string : undefined;
  const requestId = safe('request_id');
  const stage = safe('stage');
  const code = safe('code');
  if (!requestId || !stage || !code) return new Error(fallback);
  const failure: DemoExecutionFailure = {
    request_id: requestId, stage, code,
    provider: safe('provider'), operation: safe('operation'), remote_code: safe('remote_code'),
    http_status: typeof fields.http_status === 'number' ? fields.http_status : undefined,
    message: typeof fields.message === 'string' ? fields.message.slice(0, 256) : fallback,
    asr: safeASRDiagnostics(fields.asr),
  };
  const parts = Object.entries(failure).filter(([key, item]) => key !== 'message' && key !== 'asr' && item !== undefined)
    .map(([key, item]) => key + '=' + item);
  return new DemoExecutionError(failure.message + ' (' + parts.join(', ') + ')', failure);
}

