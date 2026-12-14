import { Alert, Button, Empty, Input, Select, Table, Tabs, theme, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import React, { useMemo, useState } from 'react';
import type { SessionMessage } from './sessionProjection';
import { downloadTurnExport } from './trajectoryExport';
import { duration, type ExecutionRecord, firstOutputLatency } from './trajectoryModel';

type Props = {
  records: ExecutionRecord[];
  messages: SessionMessage[];
  incomplete: boolean;
  onExport?: () => void;
};

const labels: Record<string, string> = { context: '上下文', model: '模型', tool: '工具', tool_network: '工具网络', turn: '轮次', audio: '语音', asr: '语音识别', memory: '记忆', rag: '知识检索', skill: '技能', device_skill: '设备控制', vision: '画面读取' };
const colors: Record<string, string> = { context: '#8a96a6', model: '#527ac1', tool: '#b18b4f', audio: '#4d9b8b', memory: '#8c70b5', rag: '#388e91', skill: '#b477a0' };

const viewLabels: Record<NonNullable<ExecutionRecord['vision']>['outcome'], string> = {
  ok: '读取成功',
  stale: '画面已过期',
  unavailable: '画面不可用',
  canceled: '已取消',
};

const decisionLabels: Record<NonNullable<ExecutionRecord['controlDecision']>['outcome'], string> = {
  submitted: '已提交',
  duplicate_ignored: '重复已忽略',
  budget_exceeded: '超出预算',
  dispatch_failed: '提交失败',
  unauthorized: '未授权',
};

function RecordStatus({ record }: { record: ExecutionRecord }) {
  if (record.vision) return <Typography.Text type="secondary">{viewLabels[record.vision.outcome]}</Typography.Text>;
  if (record.controlDecision) {
    return <Typography.Text type={record.error ? 'danger' : 'secondary'}>{decisionLabels[record.controlDecision.outcome]}</Typography.Text>;
  }
  if (record.error || record.interrupted) return <Typography.Text type="danger">{record.error || '未完成'}</Typography.Text>;
  if (record.end !== undefined) return <Typography.Text type="secondary">完成</Typography.Text>;
  return <Typography.Text type="secondary">运行中</Typography.Text>;
}

function Overview({ records, selected, onSelect }: {
  records: ExecutionRecord[]; selected?: string; onSelect: (key: string) => void;
}) {
  const { token } = theme.useToken();
  const serverRecords = records.filter((record) => record.clock !== 'browser');
  const times = serverRecords.flatMap((record) => [record.start, record.firstOutput, record.end].filter((time): time is number => time !== undefined));
  if (!times.length) return null;
  const origin = Math.min(...times);
  const span = Math.max(1, Math.max(...times) - origin);
  return (
    <section aria-label="执行时间概览" style={{ borderBottom: `1px solid ${token.colorBorderSecondary}`, padding: '12px 16px' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 8 }}>
        <Typography.Text strong>时间概览</Typography.Text>
        <Typography.Text type="secondary">{span} ms</Typography.Text>
      </div>
      <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 11, color: token.colorTextSecondary }}>
        {[0, 0.25, 0.5, 0.75, 1].map((fraction) => <span key={fraction}>{Math.round(span * fraction)} ms</span>)}
      </div>
      <div style={{ position: 'relative', height: 82, borderTop: `1px solid ${token.colorBorderSecondary}`, overflow: 'hidden' }}>
        {[0, 25, 50, 75, 100].map((percent) => (
          <div key={percent} style={{ position: 'absolute', left: `${percent}%`, top: 0, bottom: 0, borderLeft: `1px solid ${token.colorBorderSecondary}` }} />
        ))}
        {serverRecords.slice(-18).map((record, index) => {
          if (record.start === undefined) return null;
          const elapsed = duration(record);
          const first = firstOutputLatency(record);
          const shown = elapsed ?? first;
          const fill = colors[record.kind] || token.colorTextSecondary;
          const waitPercent = first !== undefined && shown ? Math.min(100, first / shown * 100) : 0;
          return (
            <button key={record.key} type="button" aria-label={record.name} title={`${record.name} · ${elapsed ?? '运行中'} ms`}
              onClick={() => onSelect(record.key)}
              style={{
                position: 'absolute', left: `${(record.start - origin) / span * 100}%`,
                top: 4 + index % 6 * 13, width: shown === undefined ? 3 : `${shown / span * 100}%`,
                minWidth: 3, height: 9, padding: 0, borderRadius: 2,
                border: selected === record.key ? `1px solid ${token.colorText}` : 0,
                background: first === undefined ? fill : `linear-gradient(to right, ${fill}66 ${waitPercent}%, ${fill} ${waitPercent}%)`, cursor: 'pointer',
              }} />
          );
        })}
      </div>
    </section>
  );
}

function DetailText({ value }: { value?: string }) {
  const { token } = theme.useToken();
  return value ? <pre style={{ margin: 0, padding: 12, fontSize: 12, lineHeight: 1.6, whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', background: token.colorFillQuaternary, borderRadius: 4 }}>{value}</pre>
    : <Typography.Text type="secondary">暂无记录</Typography.Text>;
}

function Inspector({ record, close }: { record: ExecutionRecord; close: () => void }) {
  const { token } = theme.useToken();
  const elapsed = duration(record);
  const first = firstOutputLatency(record);
  return (
    <section aria-label="执行详情" style={{ minWidth: 0, flex: '1 1 300px', padding: '12px 16px', borderLeft: `1px solid ${token.colorBorderSecondary}`, overflow: 'auto' }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <Typography.Text strong>{record.name}</Typography.Text>
        <Button type="text" size="small" onClick={close}>关闭</Button>
      </div>
      <Tabs size="small" items={[
        { key: 'overview', label: '概览', children: (
          <div style={{ display: 'grid', gap: 12 }}>
            <RecordStatus record={record} />
            {record.failure && <>
              <Typography.Text strong>异常详情</Typography.Text>
              <DetailText value={JSON.stringify(record.failure, null, 2)} />
            </>}
            <div>类型：{labels[record.kind] || record.kind}</div>
            {record.vision && <>
              <div>{viewLabels[record.vision.outcome]} · {record.vision.provider === 'openai' ? 'OpenAI' : 'Responses 兼容服务'}</div>
              {record.vision.outcome === 'ok' && <div>
                {record.vision.cache_hit ? '复用本轮画面' : '读取最新帧'} · {record.vision.width} × {record.vision.height} · {record.vision.bytes} B · 帧龄 {record.vision.age_ms} ms
              </div>}
            </>}
            {record.controlDecision && <>
              <div>控制类型：{record.controlDecision.kind === 'action' ? '动作' : '表情'}</div>
              <div>授权引用：{record.controlDecision.reference ?? '—'}</div>
              <Typography.Text type="secondary">Agent 决策，不代表设备确认或物理执行完成。</Typography.Text>
            </>}
            <div>耗时：{elapsed === undefined ? '—' : `${elapsed} ms`}</div>
            {first !== undefined && <div>首输出等待：{first} ms</div>}
            {record.kind === 'audio' ? <>
              <Typography.Text strong>输入 / 参数</Typography.Text>
              <DetailText value={record.input} />
              <Typography.Text strong>{record.name === 'TTS submitted text' ? '实际提交的合成文本（含 Audio Tag）' : '输出'}</Typography.Text>
              <DetailText value={record.output} />
            </> : <>
              <div>输入 Token：{record.usage?.prompt_tokens ?? '—'}</div>
              <div>输出 Token：{record.usage?.completion_tokens ?? '—'}</div>
              <div>总 Token：{record.usage?.total_tokens ?? '—'}</div>
            </>}
            {record.kind === 'model' && <>
              <div>推理 Token：{record.usage?.completion_token_details?.reasoning_tokens ?? '—'}</div>
              <div>结束原因：{record.finishReason ?? '—'}</div>
            </>}
          </div>
        ) },
        { key: 'input', label: '输入', children: <DetailText value={record.input} /> },
        { key: 'output', label: '输出', children: <DetailText value={record.output} /> },
        { key: 'timing', label: '计时', children: (
          <div style={{ display: 'grid', gap: 12 }}>
            {record.clock === 'browser' && <Typography.Text type="secondary">浏览器实测，不与服务端时间轴混合</Typography.Text>}
            <div>开始：{record.start === undefined ? '—' : record.clock === 'browser' ? `${record.start} ms (performance)` : new Date(record.start).toISOString()}</div>
            <div>结束：{record.end === undefined ? '—' : record.clock === 'browser' ? `${record.end} ms (performance)` : new Date(record.end).toISOString()}</div>
            <div>持续时间：{elapsed === undefined ? '—' : `${elapsed} ms`}</div>
          </div>
        ) },
      ]} />
    </section>
  );
}

export default function Trajectory({ records, messages, incomplete, onExport }: Props) {
  const [selected, setSelected] = useState<string>();
  const [query, setQuery] = useState('');
  const [turnChoice, setTurnChoice] = useState<number | 'all'>('all');
  const { token } = theme.useToken();
  const turns = useMemo(() => [...new Set(records.map((item) => item.turn))].sort((a, b) => b - a), [records]);
  const turn = typeof turnChoice === 'number' && turns.includes(turnChoice) ? turnChoice : 'all';
  const exportTurn = turn === 'all' ? turns[0] : turn;
  const visible = useMemo(() => turn === 'all' ? records : records.filter((item) => item.turn === turn), [records, turn]);
  const record = visible.find((item) => item.key === selected);
  const filtered = useMemo(() => visible.filter((item) =>
    [item.name, item.kind, item.input, item.output, item.error, item.controlDecision && JSON.stringify(item.controlDecision), item.failure && JSON.stringify(item.failure)].some((value) => value?.toLowerCase().includes(query.toLowerCase())),
  ), [query, visible]);
  const columns: ColumnsType<ExecutionRecord> = [
    { title: '轮次', dataIndex: 'turn', width: 64 },
    { title: '类型', dataIndex: 'kind', width: 76, render: (kind: string) => labels[kind] || kind },
    { title: '执行记录', dataIndex: 'name', ellipsis: true, render: (name: string, item) => (
      <Button type="link" size="small" style={{ padding: 0, maxWidth: '100%' }} onClick={() => setSelected(item.key)}>{name}</Button>
    ) },
    { title: '状态', width: 88, render: (_, item) => <RecordStatus record={item} /> },
    { title: 'Token', width: 72, align: 'right', render: (_, item) => item.usage?.total_tokens ?? '—' },
    { title: '首输出', width: 90, align: 'right', render: (_, item) => firstOutputLatency(item) === undefined ? '—' : `${firstOutputLatency(item)} ms` },
    { title: '耗时', width: 90, align: 'right', render: (_, item) => duration(item) === undefined ? '—' : `${duration(item)} ms` },
  ];
  if (!records.length) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="发送一条消息，查看 Agent 实时执行轨迹" />;
  return (
    <div style={{ border: `1px solid ${token.colorBorderSecondary}`, borderRadius: 6, minWidth: 0 }}>
      <Overview records={visible} selected={selected} onSelect={setSelected} />
      {incomplete && <Alert type="warning" message="部分执行事件未送达，轨迹可能不完整" />}
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'center', padding: '8px 12px', borderBottom: `1px solid ${token.colorBorderSecondary}` }}>
        <Select<number | 'all'> size="small" aria-label="对话轮次" value={turn}
          options={[{ value: 'all', label: '全部轮次' }, ...turns.map((value) => ({ value, label: `第 ${value} 轮` }))]}
          onChange={(value) => { setTurnChoice(value); setSelected(undefined); }} style={{ minWidth: 120 }} />
        <Button size="small" disabled={exportTurn === undefined}
          onClick={() => { if (onExport) onExport(); else if (exportTurn !== undefined) downloadTurnExport(records, messages, exportTurn, incomplete); }}>
          {turn === 'all' ? '导出最新一轮 JSON' : `导出第 ${turn} 轮 JSON`}
        </Button>
        <Input.Search size="small" placeholder="搜索执行记录" value={query} onChange={(event) => setQuery(event.target.value)} style={{ maxWidth: 240 }} />
        <Typography.Text type="secondary">{filtered.length} 条记录</Typography.Text>
      </div>
      <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'stretch' }}>
        <div style={{ flex: '3 1 550px', minWidth: 0 }}>
          <Table<ExecutionRecord> rowKey="key" size="small" columns={columns} dataSource={filtered} pagination={false} scroll={{ x: 640, y: 380 }} />
        </div>
        {record && <Inspector record={record} close={() => setSelected(undefined)} />}
      </div>
    </div>
  );
}
