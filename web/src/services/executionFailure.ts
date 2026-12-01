export type DemoExecutionFailure = {
  request_id: string;
  stage: string;
  code: string;
  provider?: string;
  operation?: string;
  remote_code?: string;
  http_status?: number;
  message: string;
};

export class DemoExecutionError extends Error {
  constructor(message: string, readonly failure?: DemoExecutionFailure) {
    super(message);
    this.name = 'DemoExecutionError';
  }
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
  };
  const parts = Object.entries(failure).filter(([key, item]) => key !== 'message' && item !== undefined)
    .map(([key, item]) => key + '=' + item);
  return new DemoExecutionError(failure.message + ' (' + parts.join(', ') + ')', failure);
}

