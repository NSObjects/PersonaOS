import { Alert, Button, Drawer, Empty, Select, Space, Spin, Tag, Typography } from 'antd';
import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { type DeviceControlReceipt, type DeviceInstance, type DeviceTrace, listDeviceTraces } from '@/services/admin';
import Trajectory from './Trajectory';
import { buildDeviceTraceExport, downloadTraceJSON } from './trajectoryExport';
import { applyExecutionEvent, type ExecutionRecord, settleExecutionTurn } from './trajectoryModel';

const actionStatus: Record<DeviceControlReceipt['status'], { label: string; color: string }> = {
  sent: { label: '已发送，等待确认', color: 'default' },
  accepted: { label: '设备接受或排队', color: 'success' },
  rejected: { label: '设备拒绝', color: 'error' },
  unknown: { label: '结果不确定', color: 'warning' },
};

export default function DeviceTracePanel({ device, onClose }: { device: DeviceInstance; onClose: () => void }) {
  const [traces, setTraces] = useState<DeviceTrace[]>([]);
  const [selected, setSelected] = useState<string>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);
  const refresh = useCallback(async () => {
    setLoading(true);
    setError(false);
    try {
      setTraces(await listDeviceTraces(device.id));
    } catch {
      setError(true);
    } finally {
      setLoading(false);
    }
  }, [device.id]);
  useEffect(() => { void refresh(); }, [refresh]);
  const trace = traces.find((item) => item.request_id === selected) ?? traces[0];
  const controls: DeviceControlReceipt[] = trace?.controls ?? trace?.actions?.map((action) => ({ ...action, kind: 'action' })) ?? [];
  const records = useMemo(() => {
    if (!trace) return [];
    const events = trace.events ?? [];
    const observed = events.reduce<ExecutionRecord[]>((all, event) => applyExecutionEvent(all, trace.turn, event), []);
    return settleExecutionTurn(observed, trace.turn);
  }, [trace]);
  const exportTrace = () => {
    if (trace) downloadTraceJSON(buildDeviceTraceExport(trace), 'personaos-device-' + device.id + '-' + trace.request_id.replaceAll(':', '-') + '.json');
  };
  return (
    <Drawer title={'设备执行轨迹 #' + device.id} open onClose={onClose} size="large"
      extra={<Button loading={loading} onClick={() => void refresh()}>刷新</Button>}>
      <Typography.Paragraph type="secondary">仅显示当前服务进程近期已结束的轮次，重启后清空。对话正文、工具参数及凭证不记录。</Typography.Paragraph>
      {error && <Alert type="error" showIcon message="获取设备执行轨迹失败" />}
      <Spin spinning={loading}>
        {trace ? <Space direction="vertical" size="middle" style={{ width: '100%' }}>
          <Select aria-label="设备对话轮次" style={{ width: '100%' }} value={trace.request_id}
            options={traces.map((item) => ({ value: item.request_id, label: new Date(item.started_at).toLocaleString() + ' · 第 ' + item.turn + ' 轮 · ' + (item.failure?.code ?? '完成') }))}
            onChange={setSelected} />
          <Typography.Text>会话：{trace.session_id} · 模式：{trace.mode}</Typography.Text>
          <Typography.Text>总耗时 {trace.duration_ms} ms · 首包 {trace.downlink_packets ? trace.first_downlink_ms + ' ms' : '—'} · 下行 {trace.downlink_packets} 包</Typography.Text>
          {trace.failure && <Alert type="error" showIcon message={trace.failure.code} description={JSON.stringify(trace.failure)} />}
          {!!controls.length && <Space direction="vertical" style={{ width: '100%' }}>
            <Typography.Title level={5}>设备控制记录</Typography.Title>
            <Typography.Text type="secondary">动作接受不代表物理完成；表情无回执，不代表已显示。时间为服务端观测时间，刷新可获取迟到的动作回执。</Typography.Text>
            {controls.map((control) => {
              const status = control.kind === 'expression' && control.status === 'sent'
                ? { label: '已发送，无设备回执', color: 'default' }
                : actionStatus[control.status] ?? actionStatus.unknown;
              return <Space key={control.kind + ':' + (control.rpc_id ?? control.reference)} direction="vertical" size={2} style={{ width: '100%' }}>
                <Space wrap><Typography.Text>{control.kind === 'action' ? '动作' : '表情'}</Typography.Text><Typography.Text code>{control.reference}</Typography.Text><Tag color={status.color}>{status.label}</Tag></Space>
                <Typography.Text type="secondary">{control.rpc_id !== undefined ? 'RPC #' + control.rpc_id + ' · ' : ''}首次观测 {new Date(control.first_observed_at).toLocaleString()} · 更新 {new Date(control.updated_at).toLocaleString()}</Typography.Text>
              </Space>;
            })}
          </Space>}
          <Button onClick={exportTrace}>导出本轮完整诊断 JSON</Button>
          <Trajectory key={trace.request_id} records={records} messages={[]} incomplete={trace.dropped_events > 0} onExport={exportTrace} />
        </Space> : <Empty description="暂无已完成的设备对话轨迹" />}
      </Spin>
    </Drawer>
  );
}
