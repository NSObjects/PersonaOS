import { Alert, Button, Modal, Popconfirm, Space, Table, Typography, Upload, message } from 'antd';
import React, { useEffect, useRef, useState } from 'react';
import {
  type CapabilityResource, type KnowledgeSource, type KnowledgeSourcesResult,
  appendKnowledgeSource, listKnowledgeSources, reindexKnowledgeSource, removeKnowledgeSource, replaceKnowledgeSource,
} from '@/services/admin';

const accepted = '.txt,.md,.markdown,.csv,.tsv,.pdf';

function validateDocument(file: File) {
  const pdf = /\.pdf$/i.test(file.name);
  if (file.size <= 0) throw new Error('文档不能为空');
  if (pdf && file.size > 4 * 1024 * 1024) {
    throw new Error('PDF 文件不能超过 4 MiB');
  }
  if (!pdf && (file.size > 64 * 1024 || !/\.(txt|md|markdown|csv|tsv)$/i.test(file.name))) {
    throw new Error('请选择不超过 64 KiB 的 TXT、Markdown、CSV、TSV 或不超过 4 MiB 的 PDF 文件');
  }
}

async function readDocument(file: File): Promise<{ file: File } | { filename: string; text: string }> {
  if (/\.pdf$/i.test(file.name)) return { file };
  const text = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer());
  if (!text.trim()) throw new Error('文档不能为空');
  return { filename: file.name, text };
}

type Props = {
  resource: CapabilityResource;
  canUpdate: boolean;
  onChanged: () => void;
  onClose: () => void;
};

export default function KnowledgeSources({ resource, canUpdate, onChanged, onClose }: Props) {
  const [snapshot, setSnapshot] = useState<KnowledgeSourcesResult>();
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [refresh, setRefresh] = useState(0);
  const mutation = useRef(false);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setSnapshot(undefined);
    setError('');
    void listKnowledgeSources(resource.id, controller.signal).then((value) => {
      if (!controller.signal.aborted) setSnapshot(value);
    }).catch(() => {
      if (!controller.signal.aborted) setError('来源列表读取失败，请检查权限、原文归档及索引状态。');
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [resource.id, refresh]);

  const mutate = async (run: (version: string) => Promise<CapabilityResource>) => {
    if (!snapshot || loading || mutation.current || !canUpdate) return;
    mutation.current = true;
    setBusy(true);
    setError('');
    try {
      await run(snapshot.version);
      message.success('知识来源已更新');
      setSnapshot(undefined);
      setRefresh((value) => value + 1);
      onChanged();
    } catch {
      setError('操作失败。若版本已被其他请求更新，请刷新来源列表后重试。');
    } finally {
      mutation.current = false;
      setBusy(false);
    }
  };

  const upload = async (file: File, sourceId?: string) => {
    try {
      validateDocument(file);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '文档读取失败');
      return;
    }
    await mutate(async (version) => {
      const data = await readDocument(file);
      return sourceId
        ? replaceKnowledgeSource(resource.id, sourceId, version, data)
        : appendKnowledgeSource(resource.id, data);
    });
  };

  const disabled = busy || loading || !snapshot;

  return (
    <Modal title={`知识来源 · ${resource.name}`} open width={850} footer={null}
      closable={!busy} maskClosable={!busy} keyboard={!busy} onCancel={() => { if (!busy) onClose(); }}>
      <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
        <Alert type="info" showIcon message="来源独立维护，修改只生成新版本，不覆盖已发布设备配置。设备类型需重新应用配置才能使用新知识。" />
        <Space wrap>
          <Button disabled={busy || loading} onClick={() => setRefresh((value) => value + 1)}>刷新</Button>
          {canUpdate && <Upload accept={accepted} showUploadList={false} disabled={disabled}
            beforeUpload={(file) => { void upload(file); return false; }}>
            <Button type="primary" disabled={disabled}>增量导入</Button>
          </Upload>}
          {busy && <Typography.Text type="secondary">正在处理知识来源…</Typography.Text>}
        </Space>
        <Typography.Text type="secondary">TXT / Markdown / CSV / TSV：UTF-8，最多 64 KiB。PDF：最多 4 MiB、128 页，仅支持可提取文本的文档。</Typography.Text>
        {error && <Alert type="error" showIcon message={error} />}
        <Typography.Text type="secondary" copyable={Boolean(snapshot)}>当前版本：{snapshot?.version ?? '—'}</Typography.Text>
        <Table<KnowledgeSource> rowKey="source_id" size="small" loading={loading}
          dataSource={snapshot?.sources ?? []} pagination={{ pageSize: 10 }}
          columns={[
            { title: '来源名称', dataIndex: 'name', ellipsis: true },
            { title: '来源修订', dataIndex: 'revision', ellipsis: true },
            { title: '内容指纹', dataIndex: 'content_sha256', ellipsis: true, render: (hash: string) => <Typography.Text copyable>{hash.slice(0, 12)}…</Typography.Text> },
            ...(canUpdate ? [{
              title: '操作',
              key: 'actions',
              render: (_: unknown, source: KnowledgeSource) => (
                <Space size="small" wrap>
                  <Upload accept={accepted} showUploadList={false} disabled={disabled}
                    beforeUpload={(file) => { void upload(file, source.source_id); return false; }}>
                    <Button type="link" size="small" disabled={disabled}>更新</Button>
                  </Upload>
                  <Popconfirm title="重新索引该来源？" onConfirm={() => mutate((version) => reindexKnowledgeSource(resource.id, source.source_id, version))}>
                    <Button type="link" size="small" disabled={disabled}>重建</Button>
                  </Popconfirm>
                  <Popconfirm title="从当前版本移除此来源？" onConfirm={() => mutate((version) => removeKnowledgeSource(resource.id, source.source_id, version))}>
                    <Button type="link" danger size="small" disabled={disabled || (snapshot?.sources.length ?? 0) <= 1}>移除</Button>
                  </Popconfirm>
                </Space>
              ),
            }] : []),
          ]} />
        {snapshot?.sources.length === 1 && <Typography.Text type="secondary">当前版本至少需要一个来源。</Typography.Text>}
      </Space>
    </Modal>
  );
}
