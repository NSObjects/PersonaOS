import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  type DeviceInstance,
  type DeviceVisionStatus,
  getDeviceVisionFrame,
  getDeviceVisionStatus,
} from '@/services/admin';
import DeviceVisionPanel from './DeviceVisionPanel';

vi.mock('@/services/admin', () => ({
  getDeviceVisionFrame: vi.fn(),
  getDeviceVisionStatus: vi.fn(),
}));

const device: DeviceInstance = {
  id: 7,
  mac: '02:00:00:00:00:07',
  device_type_id: 1,
  enabled: true,
  created_at: '2026-12-01T00:00:00Z',
};
const running: DeviceVisionStatus = {
  online: true,
  negotiated: true,
  enabled: true,
  revision: 1,
  delivery: 'running',
  attempts: 1,
  frame: { accepted: 1, rejected: 0, fresh: true },
};

describe('DeviceVisionPanel', () => {
  let container: HTMLDivElement;
  let root: Root;
  const status = vi.mocked(getDeviceVisionStatus);
  const frame = vi.mocked(getDeviceVisionFrame);

  beforeEach(() => {
    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
    vi.useFakeTimers();
    status.mockReset();
    frame.mockReset();
    container = document.createElement('div');
    document.body.append(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    vi.restoreAllMocks();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('shows expired metadata and rejected uploads without fetching an expired JPEG', async () => {
    status.mockResolvedValue({
      ...running,
      frame: { accepted: 1, rejected: 2, last_error: 429, fresh: false, sequence: 42 },
    });
    await act(async () => root.render(<DeviceVisionPanel device={device} onClose={vi.fn()} />));
    expect(document.body.textContent).toContain('画面已过期');
    expect(document.body.textContent).toContain('HTTP 429');
    expect(document.body.textContent).toContain('1 / 2');
    expect(frame).not.toHaveBeenCalled();
  });

  it('revokes the JPEG URL and stops requesting frames when the device goes offline', async () => {
    const imageURL = 'blob:device-frame';
    vi.spyOn(URL, 'createObjectURL').mockReturnValue(imageURL);
    const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    status.mockResolvedValueOnce(running).mockResolvedValue({
      ...running,
      online: false,
      frame: { accepted: 1, rejected: 0, fresh: false },
    });
    frame.mockResolvedValueOnce(new Blob(['frame'], { type: 'image/jpeg' }));

    await act(async () => root.render(<DeviceVisionPanel device={device} onClose={vi.fn()} />));
    const image = () => document.querySelector('img[alt="设备最新摄像头画面"]');
    expect(image()?.getAttribute('src')).toBe(imageURL);

    await act(async () => vi.advanceTimersByTimeAsync(1000));
    expect(document.body.textContent).toContain('设备离线');
    expect(image()).toBeNull();
    expect(revoke).toHaveBeenCalledExactlyOnceWith(imageURL);
    expect(frame).toHaveBeenCalledTimes(1);
  });

  it('aborts an in-flight frame on unmount and discards its late response', async () => {
    const create = vi.spyOn(URL, 'createObjectURL');
    status.mockResolvedValue(running);
    const pending = Promise.withResolvers<Blob>();
    frame.mockReturnValueOnce(pending.promise);

    await act(async () => root.render(<DeviceVisionPanel device={device} onClose={vi.fn()} />));
    const signal = frame.mock.lastCall?.[1];
    expect(signal?.aborted).toBe(false);

    await act(async () => root.render(null));
    expect(signal?.aborted).toBe(true);

    await act(async () => {
      pending.resolve(new Blob(['late frame'], { type: 'image/jpeg' }));
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(create).not.toHaveBeenCalled();
    expect(status).toHaveBeenCalledTimes(1);
  });
});
