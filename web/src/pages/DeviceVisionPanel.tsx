import { Alert, Descriptions, Drawer, Empty, Space, Spin, Tag, Typography } from 'antd';
import React, { useEffect, useState } from 'react';

import {
  type DeviceInstance, type DeviceVisionStatus, getDeviceVisionFrame, getDeviceVisionStatus,
} from '@/services/admin';

const deliveryLabels: Record<DeviceVisionStatus['delivery'], string> = {
  unconfigured: '未同步', pending: '等待确认', running: '运行中',
  stopped: '已停止', error: '设备报告异常', unconfirmed: '设备未确认',
};

function unavailable(status?: DeviceVisionStatus): string {
  if (!status) return '等待视觉状态';
  if (!status.online) return '设备离线';
  if (!status.negotiated) return '设备未协商视觉协议';
  if (!status.enabled) return '已发布视觉配置关闭';
  return status.frame.sequence ? '画面已过期' : '暂无新鲜画面';
}

// This panel observes a running camera. It never starts capture or changes
// policy. Unmount aborts requests and releases the only retained image URL.
export default function DeviceVisionPanel({ device, onClose }: { device: DeviceInstance; onClose: () => void }) {
  const [status, setStatus] = useState<DeviceVisionStatus>();
  const [imageURL, setImageURL] = useState<string>();
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let active = true;
    let controller: AbortController | undefined;
    let next: ReturnType<typeof setTimeout> | undefined;
    let deadline: ReturnType<typeof setTimeout> | undefined;
    let expiry: ReturnType<typeof setTimeout> | undefined;
    let currentURL: string | undefined;

    const clearImage = () => {
      clearTimeout(expiry);
      if (currentURL) URL.revokeObjectURL(currentURL);
      currentURL = undefined;
      if (active) setImageURL(undefined);
    };

    const refresh = async () => {
      controller = new AbortController();
      const signal = controller.signal;
      deadline = setTimeout(() => controller?.abort(), 4000);
      try {
        const result = await getDeviceVisionStatus(device.id, signal);
        if (!active || signal.aborted) return;
        setStatus(result);
        setError(undefined);
        if (!result.online || !result.negotiated || !result.enabled || !result.frame.fresh) {
          clearImage();
          return;
        }
        const blob = await getDeviceVisionFrame(device.id, signal);
        if (!active || signal.aborted) return;
        clearImage();
        if (blob) {
          currentURL = URL.createObjectURL(blob);
          setImageURL(currentURL);
          // Do not retain a displayed image indefinitely if the network
          // stalls; backend TTL is independently enforced on every read.
          expiry = setTimeout(clearImage, 2000);
        }
      } catch (cause) {
        if (!active) return;
        clearImage();
        setStatus(undefined);
        setError(signal.aborted ? '视觉请求超时' : cause instanceof Error ? cause.message : '视觉预览失败');
      } finally {
        clearTimeout(deadline);
        if (active) {
          setLoading(false);
          // Schedule after completion, never overlap requests.
          next = setTimeout(() => { void refresh(); }, 1000);
        }
      }
    };

    void refresh();
    return () => {
      active = false;
      controller?.abort();
      clearTimeout(next);
      clearTimeout(deadline);
      clearImage();
    };
  }, [device.id]);

  return (
    <Drawer title={`设备视觉预览 #${device.id}`} open onClose={onClose} size="large">
      <Space direction="vertical" size="middle" style={{ width: '100%' }}>
        <Typography.Text type="secondary">只读取当前设备最近一张授权画面。关闭窗口后停止刷新，不保存历史图片。</Typography.Text>
        {error && <Alert type="error" showIcon message={error} />}
        <Spin spinning={loading}>
          {status && <Descriptions column={2} size="small" bordered>
            <Descriptions.Item label="设备连接"><Tag color={status.online ? 'success' : 'default'}>{status.online ? '在线' : '离线'}</Tag></Descriptions.Item>
            <Descriptions.Item label="视觉协议">{status.negotiated ? '已协商' : '未协商'}</Descriptions.Item>
            <Descriptions.Item label="发布配置">{status.negotiated ? (status.enabled ? '启用' : '关闭') : '—'}</Descriptions.Item>
            <Descriptions.Item label="配置版本">{status.revision || '—'}</Descriptions.Item>
            <Descriptions.Item label="采集间隔">{status.interval_ms ? `${status.interval_ms} ms` : '—'}</Descriptions.Item>
            <Descriptions.Item label="配置下发">{deliveryLabels[status.delivery] ?? '未知'} · {status.attempts} 次</Descriptions.Item>
            <Descriptions.Item label="接收 / 拒绝">{status.frame.accepted} / {status.frame.rejected}</Descriptions.Item>
            <Descriptions.Item label="最近上传错误">{status.frame.last_error ? `HTTP ${status.frame.last_error}` : '—'}</Descriptions.Item>
            <Descriptions.Item label="帧序号">{status.frame.sequence ?? '—'}</Descriptions.Item>
            <Descriptions.Item label="最新帧">{status.frame.fresh ? '新鲜' : status.frame.sequence ? '已过期' : '暂无'}</Descriptions.Item>
            <Descriptions.Item label="图像尺寸">{status.frame.width && status.frame.height ? `${status.frame.width} × ${status.frame.height}` : '—'}</Descriptions.Item>
            <Descriptions.Item label="图像大小">{status.frame.bytes ? `${(status.frame.bytes / 1024).toFixed(1)} KiB` : '—'}</Descriptions.Item>
            <Descriptions.Item label="接收时间" span={2}>{status.frame.received_at ? new Date(status.frame.received_at).toLocaleString() : '—'}</Descriptions.Item>
          </Descriptions>}
          {imageURL
            ? <img src={imageURL} alt="设备最新摄像头画面" style={{ display: 'block', width: '100%', maxHeight: 480, objectFit: 'contain', marginTop: 16, background: '#111' }} />
            : <Empty description={error ? '画面不可用' : unavailable(status)} style={{ marginTop: 24 }} />}
        </Spin>
      </Space>
    </Drawer>
  );
}
