import { Alert, Button, Card, Space, Spin, Tag, Typography } from 'antd';
import React, { useEffect, useState } from 'react';

import { type DemoMemoryEntry, type DemoMemoryEntryPage, listDemoMemoryEntries } from '@/services/admin';

const kindLabels: Record<string, string> = {
  preference: '偏好', experience: '经历', agreement: '约定', goal: '目标',
};

export default function MemoryEntries({ deviceId, disabled, onReviewDelete }: {
  deviceId: number; disabled: boolean; onReviewDelete?: (entry: DemoMemoryEntry) => void;
}) {
  const [cursor, setCursor] = useState('0');
  const [previous, setPrevious] = useState<string[]>([]);
  const [attempt, setAttempt] = useState(0);
  const [page, setPage] = useState<DemoMemoryEntryPage>();
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    setPage(undefined);
    setLoading(true);
    setFailed(false);
    void listDemoMemoryEntries(deviceId, cursor, controller.signal).then((value) => {
      if (!controller.signal.aborted) setPage(value);
    }).catch(() => {
      if (!controller.signal.aborted) setFailed(true);
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [deviceId, cursor, attempt]);

  const next = () => {
    if (disabled || loading || !page?.next_cursor) return;
    setPrevious((current) => [...current, cursor]);
    setCursor(page.next_cursor);
    setLoading(true);
  };
  const back = () => {
    if (disabled || loading || !previous.length) return;
    setCursor(previous[previous.length - 1]);
    setPrevious((current) => current.slice(0, -1));
    setLoading(true);
  };

  return (
    <Space orientation="vertical" size="small" style={{ width: '100%' }}>
      <Typography.Text strong>独立记忆条目</Typography.Text>
      <Typography.Text type="secondary">从已完成的对话异步整理，可查看原文依据。删除单条记忆时需要复核核心摘要。</Typography.Text>
      {failed && <Alert type="error" showIcon message="独立记忆读取失败" action={<Button size="small" disabled={disabled} onClick={() => setAttempt((value) => value + 1)}>重试</Button>} />}
      {loading ? <Spin /> : page && (
        <>
          {page.entries.length === 0 && <Typography.Text type="secondary">暂无独立记忆条目</Typography.Text>}
          {page.entries.map((entry) => (
            <Card key={entry.id} size="small">
              <Space orientation="vertical" size="small" style={{ width: '100%' }}>
                <Space wrap>
                  <Tag>{kindLabels[entry.kind] ?? entry.kind}</Tag>
                  <Typography.Text type="secondary">{new Date(entry.source_at).toLocaleString()}</Typography.Text>
                  {onReviewDelete && <Button danger type="link" size="small" disabled={disabled || loading}
                    onClick={() => onReviewDelete(entry)}>复核并删除</Button>}
                </Space>
                <Typography.Paragraph style={{ whiteSpace: 'pre-wrap', marginBottom: 0 }}>{entry.content}</Typography.Paragraph>
                <Typography.Text type="secondary">原文依据</Typography.Text>
                <Typography.Paragraph style={{ whiteSpace: 'pre-wrap', marginBottom: 0 }}>{entry.source_quote}</Typography.Paragraph>
              </Space>
            </Card>
          ))}
        </>
      )}
      <Space>
        <Button size="small" onClick={back} disabled={disabled || loading || !previous.length}>上一页</Button>
        <Typography.Text type="secondary">第 {previous.length + 1} 页</Typography.Text>
        <Button size="small" onClick={next} disabled={disabled || loading || !page?.next_cursor}>下一页</Button>
      </Space>
    </Space>
  );
}
