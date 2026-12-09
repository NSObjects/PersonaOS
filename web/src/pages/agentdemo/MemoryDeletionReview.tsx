import { Alert, Button, Card, Checkbox, Input, Space, Typography } from 'antd';
import React, { useState } from 'react';
import type { DemoMemoryEntry, DemoMemorySnapshot } from '@/services/admin';

import { buildReviewedDeletion, maxReviewedCoreRunes, type ReviewedMemoryDeletion } from './reviewedDeletionPayload';

type Props = {
  entry: DemoMemoryEntry;
  snapshot: DemoMemorySnapshot;
  deleting: boolean;
  onCancel: () => void;
  onConfirm: (entryId: string, payload: ReviewedMemoryDeletion) => Promise<void>;
};

export default function MemoryDeletionReview({ entry, snapshot, deleting, onCancel, onConfirm }: Props) {
  const [stable, setStable] = useState(snapshot.stable ?? '');
  const [dynamic, setDynamic] = useState(snapshot.dynamic ?? '');
  const [reviewed, setReviewed] = useState(false);
  const [discardPending, setDiscardPending] = useState(false);
  const payload = buildReviewedDeletion(entry, snapshot, stable, dynamic, reviewed, discardPending);

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Title level={5}>复核单条记忆删除</Typography.Title>
      <Card size="small" title="将删除的条目">
        <Typography.Paragraph>{entry.content}</Typography.Paragraph>
        <Typography.Text type="secondary">原文依据：{entry.source_quote}</Typography.Text>
      </Card>
      <Alert type="warning" showIcon message="请同时检查两段核心摘要，移除与选中条目相同的事实，保留其他有效记忆。"
        description="本次操作也会丢弃该角色当前待整理内容；其他独立条目、原始对话档案和当前会话上下文不会被删除。重复事实可能仍存在于其他条目，新对话也可形成新记忆。" />
      <label htmlFor="review-stable">保留的长期偏好与约定</label>
      <Input.TextArea id="review-stable" rows={4} value={stable} disabled={deleting}
        onChange={(event) => { setStable(event.target.value); setReviewed(false); }} />
      <Typography.Text type={Array.from(stable.trim()).length > maxReviewedCoreRunes ? 'danger' : 'secondary'}>
        {Array.from(stable.trim()).length} / {maxReviewedCoreRunes} 字符
      </Typography.Text>
      <label htmlFor="review-dynamic">保留的近期目标与进展</label>
      <Input.TextArea id="review-dynamic" rows={4} value={dynamic} disabled={deleting}
        onChange={(event) => { setDynamic(event.target.value); setReviewed(false); }} />
      <Typography.Text type={Array.from(dynamic.trim()).length > maxReviewedCoreRunes ? 'danger' : 'secondary'}>
        {Array.from(dynamic.trim()).length} / {maxReviewedCoreRunes} 字符
      </Typography.Text>
      <Checkbox checked={reviewed} disabled={deleting} onChange={(event) => setReviewed(event.target.checked)}>已复核两段摘要，确认保留内容正确</Checkbox>
      <Checkbox checked={discardPending} disabled={deleting} onChange={(event) => setDiscardPending(event.target.checked)}>同意丢弃当前待整理内容，避免旧任务恢复已删除记忆</Checkbox>
      {reviewed && discardPending && !payload && <Alert type="error" showIcon message="摘要超过长度限制、含受限数字/邮箱，或版本无效，请检查后重新复核。" />}
      <Space>
        <Button disabled={deleting} onClick={onCancel}>取消</Button>
        <Button danger type="primary" loading={deleting} disabled={deleting || !payload}
          onClick={() => { if (payload && !deleting) void onConfirm(entry.id, payload); }}>确认删除并更新摘要</Button>
      </Space>
    </Space>
  );
}
