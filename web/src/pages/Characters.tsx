import { PlusOutlined } from '@ant-design/icons';
import { type ActionType, ModalForm, PageContainer, type ProColumns, type ProFormInstance, ProFormText, ProFormTextArea, ProTable } from '@ant-design/pro-components';
import { useAccess } from '@umijs/max';
import { Alert, Button, Input, message, Modal, Popconfirm, Radio, Space, Table, Tag, Typography } from 'antd';
import React, { useRef, useState } from 'react';
import CharacterProfileFields from './characters/CharacterProfileFields';
import { characterSaveInput } from './characters/profileForm';
import { type Character, type CharacterInput, type CharacterPreview, createCharacter, deleteCharacter, listCharacters, previewCharacter, updateCharacter } from '@/services/admin';

const Characters: React.FC = () => {
  const access = useAccess();
  const actionRef = useRef<ActionType | undefined>(undefined);
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<Character>();
  const [structured, setStructured] = useState(false);
  const formRef = useRef<ProFormInstance<CharacterInput> | undefined>(undefined);
  const [preview, setPreview] = useState<CharacterPreview>();
  const [previewing, setPreviewing] = useState(false);
  const [sampleMessage, setSampleMessage] = useState("");

  const showPreview = async () => {
    setPreviewing(true);
    try {
      const values = await formRef.current?.validateFields();
      if (!values) return;
      const input = characterSaveInput({ ...values, code: editing?.code ?? values.code }, structured, editing);
      setPreview(await previewCharacter({ ...input, sample_message: sampleMessage }));
    } catch (error) {
      if (error instanceof Error) message.error(error.message);
    } finally {
      setPreviewing(false);
    }
  };

  const openEditor = (character?: Character) => {
    setSampleMessage("");
    setEditing(character);
    setStructured(Boolean(character?.profile));
    setOpen(true);
  };

  const columns: ProColumns<Character>[] = [
    { title: '角色名称', dataIndex: 'name' },
    { title: '编码', dataIndex: 'code' },
    { title: '模式', search: false, render: (_, item) => <Tag>{item.profile ? '结构化' : '旧版'}</Tag> },
    { title: '身份 / 人格', ellipsis: true, search: false, render: (_, item) => item.profile?.identity ?? item.persona },
    { title: '版本', dataIndex: 'revision', search: false },
    { title: '说明', dataIndex: 'description', ellipsis: true, search: false },
    {
      title: '操作', valueType: 'option',
      render: (_, item) => [
        ...(access.canCharacterUpdate ? [
          <a key="edit" onClick={() => openEditor(item)}>编辑</a>,
        ] : []),
        ...(access.canCharacterDelete ? [
          <Popconfirm key="delete" title="删除角色"
            description={'确认删除 ' + item.name + '？已被设备类型引用的角色不可删除。'}
            onConfirm={async () => {
              await deleteCharacter(item.id);
              message.success('角色已删除');
              actionRef.current?.reload();
            }}>
            <Button type="link" danger size="small">删除</Button>
          </Popconfirm>,
        ] : []),
      ],
    },
  ];

  return (
    <PageContainer title="角色资源">
      <ProTable<Character> rowKey="id" actionRef={actionRef} columns={columns}
        search={false} pagination={false}
        request={async () => {
          const data = await listCharacters();
          return { data, success: true, total: data.length };
        }}
        toolBarRender={() => access.canCharacterCreate ? [
          <Button key="create" type="primary" icon={<PlusOutlined />}
            onClick={() => openEditor()}>新增角色</Button>,
        ] : []}
      />
      <ModalForm<CharacterInput> key={editing?.id ?? 'create'} title={editing ? '编辑角色' : '新增角色'}
        open={open} onOpenChange={setOpen} modalProps={{ destroyOnHidden: true }}
        width={860} formRef={formRef}
        initialValues={editing ?? { code: '', name: '', persona: '', description: '' }}
        onFinish={async (values) => {
          let payload: CharacterInput;
          try {
            payload = characterSaveInput(values, structured, editing);
          } catch (error) {
            message.error(error instanceof Error ? error.message : '角色配置不合法');
            return false;
          }
          if (editing) {
            await updateCharacter(editing.id, payload);
            message.success('角色已更新');
          } else {
            await createCharacter(payload);
            message.success('角色已创建');
          }
          actionRef.current?.reload();
          return true;
        }}>
        <ProFormText name="code" label="角色编码" disabled={Boolean(editing)}
          rules={[{ required: !editing, message: '请输入角色编码' },
            { pattern: /^[a-zA-Z0-9][a-zA-Z0-9_-]{1,63}$/, message: '请输入 2–64 位英文、数字、下划线或连字符' }]} />
        <ProFormText name="name" label="名称" fieldProps={{ maxLength: 160 }}
          rules={[{ required: true, message: '请输入名称' }]} />
        <Space direction="vertical" style={{ width: '100%', marginBottom: 16 }}>
          <Radio.Group value={structured ? 'structured' : 'legacy'} onChange={(event) => setStructured(event.target.value === 'structured')}>
            <Radio.Button value="legacy" disabled={Boolean(editing?.profile)}>旧版人格</Radio.Button>
            <Radio.Button value="structured">结构化角色</Radio.Button>
          </Radio.Group>
          <Alert type="info" showIcon message="角色编辑仅保存草稿，需要在设备类型中应用配置才会生效。" />
          {structured && editing && !editing.profile && (
            <Alert type="warning" showIcon message="保存后将迁移为结构化角色。旧人格仅作为参考保留，不会与新版人格重复注入，也不能直接降级。"
              description={editing.persona} />
          )}
        </Space>
        {structured ? <CharacterProfileFields /> : (
          <ProFormTextArea name="persona" label="人格设定"
            fieldProps={{ rows: 6, maxLength: 16000 }}
            rules={[{ required: true, message: '请输入人格设定' }]} />
        )}
        <ProFormTextArea name="description" label="说明" fieldProps={{ rows: 2, maxLength: 2000 }} />
        {structured && <Input.TextArea aria-label="预览测试消息" placeholder="可选：输入测试消息，预览场景示例选择（不保存）" value={sampleMessage} onChange={(event) => setSampleMessage(event.target.value)} maxLength={4000} rows={2} style={{ marginBottom: 8 }} />}
        <Button loading={previewing} onClick={showPreview}>角色 Prompt 预览</Button>
      </ModalForm>
      <Modal title="角色 Prompt 预览" open={Boolean(preview)} onCancel={() => setPreview(undefined)} footer={null} width={860}>
        {preview && (
          <Space direction="vertical" style={{ width: '100%' }}>
            <Alert type="info" showIcon message="仅编译当前表单与可选测试消息，示例预算为静态上限；实际对话还受设备能力、历史和上下文预算影响。不会保存、发布或调用模型。" />
            <Typography.Paragraph copyable={{ text: preview.instruction }}>
              <pre style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', maxHeight: 400, overflow: 'auto' }}>{preview.instruction}</pre>
            </Typography.Paragraph>
            <Table size="small" pagination={false} rowKey="ID" dataSource={preview.blocks}
              columns={[{ title: '区块', dataIndex: 'ID' }, { title: '字符', dataIndex: 'Runes' }, { title: '字节', dataIndex: 'Bytes' }]} />
            <Typography.Text>示例静态预算：{preview.example_budget} Rune</Typography.Text>
            <Table size="small" pagination={false} rowKey="ID" dataSource={preview.examples ?? []}
              columns={[{ title: '示例', dataIndex: 'ID' }, { title: '选择结果', dataIndex: 'Reason' }, { title: '字符', dataIndex: 'Runes' }]} />
          </Space>
        )}
      </Modal>
    </PageContainer>
  );
};

export default Characters;
