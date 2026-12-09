import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { ProFormTextArea } from '@ant-design/pro-components';
import { Button, Card, Form, Input, InputNumber, Select, Space, Switch, Typography } from 'antd';

const coreFields = [
  { name: 'identity', label: '身份与自我认知', required: true },
  { name: 'personality', label: '性格与价值观' },
  { name: 'behavior', label: '行为原则' },
  { name: 'speech_style', label: '语言风格' },
  { name: 'awareness', label: '认知边界' },
  { name: 'instructions', label: '补充角色指令' },
];

export default function CharacterProfileFields() {
  return (
    <>
      <Typography.Title level={5}>核心角色定义（合计最多 3000 字符）</Typography.Title>
      {coreFields.map((field) => (
        <ProFormTextArea key={field.name} name={['profile', field.name]} label={field.label}
          fieldProps={{ rows: 3, maxLength: 3000 }} rules={field.required ? [{ required: true, message: '请输入身份与自我认知' }] : []} />
      ))}
      <ProFormTextArea name={['profile', 'scenario']} label="默认互动场景" fieldProps={{ rows: 3, maxLength: 500 }} />
      <Typography.Title level={5}>开场语</Typography.Title>
      <Typography.Paragraph type="secondary">候选开场内容。当前 Web 对话通过「角色开场」显式使用第一条已发布开场语，不自动播报。</Typography.Paragraph>
      <Form.List name={['profile', 'greetings']}>
        {(fields, { add, remove }) => (
          <>
            {fields.map((field) => (
              <Space key={field.key} align="start" style={{ display: 'flex' }}>
                <Form.Item name={field.name} rules={[{ required: true, message: '请输入开场语' }]}>
                  <Input.TextArea rows={2} maxLength={500} placeholder="开场语" />
                </Form.Item>
                <Button aria-label="删除开场语" icon={<DeleteOutlined />} onClick={() => remove(field.name)} />
              </Space>
            ))}
            <Button icon={<PlusOutlined />} disabled={fields.length >= 8} onClick={() => add('')}>添加开场语</Button>
          </>
        )}
      </Form.List>
      <Typography.Title level={5} style={{ marginTop: 24 }}>示例对话</Typography.Title>
      <Typography.Paragraph type="secondary">示例用于模仿表达，不是真实历史或授权。静态模式按优先级；场景模式按本轮触发词命中数、优先级选择最多 3 组，未命中不注入。每组最多 6 轮、1500 字符。</Typography.Paragraph>
      <Form.Item name={['profile', 'example_selection']} label="示例选择方式">
        <Select placeholder="静态（默认）" options={[{ label: '静态优先级', value: 'static' }, { label: '场景触发词', value: 'contextual' }]} allowClear />
      </Form.Item>
      <Form.List name={['profile', 'examples']}>
        {(examples, { add, remove }) => (
          <Space direction="vertical" style={{ width: '100%' }}>
            {examples.map((example, index) => (
              <Card key={example.key} size="small" title={`示例 ${index + 1}`}
                extra={<Button danger size="small" onClick={() => remove(example.name)}>删除示例</Button>}>
                <Form.Item name={[example.name, 'id']} label="示例编码" rules={[{ required: true }]}>
                  <Input placeholder="example_01" maxLength={64} />
                </Form.Item>
                <Form.Item name={[example.name, 'scenario']} label="场景">
                  <Input.TextArea rows={2} maxLength={500} />
                </Form.Item>
                <Form.Item name={[example.name, 'keywords']} label="触发词（仅场景模式使用）">
                  <Select mode="tags" tokenSeparators={[",", "，"]} maxCount={8} placeholder="输入关键词后回车，最多 8 个" />
                </Form.Item>
                <Space wrap>
                  <Form.Item name={[example.name, 'priority']} label="优先级" rules={[{ required: true }]}>
                    <InputNumber min={0} max={100} precision={0} />
                  </Form.Item>
                  <Form.Item name={[example.name, 'enabled']} label="启用" valuePropName="checked">
                    <Switch />
                  </Form.Item>
                </Space>
                <Form.List name={[example.name, 'messages']}>
                  {(messages, actions) => (
                    <>
                      {messages.map((entry) => (
                        <Card key={entry.key} size="small" style={{ marginBottom: 8 }}>
                          <Form.Item name={[entry.name, 'role']} label="发言方" rules={[{ required: true }]}>
                            <Select options={[{ label: '用户', value: 'user' }, { label: '角色', value: 'assistant' }]} />
                          </Form.Item>
                          <Form.Item name={[entry.name, 'content']} label="内容" rules={[{ required: true }]}>
                            <Input.TextArea rows={2} maxLength={1500} />
                          </Form.Item>
                          <Button danger size="small" onClick={() => actions.remove(entry.name)}>删除消息</Button>
                        </Card>
                      ))}
                      <Button disabled={messages.length >= 12} icon={<PlusOutlined />}
                        onClick={() => actions.add({ role: messages.length % 2 === 0 ? 'user' : 'assistant', content: '' })}>添加消息</Button>
                    </>
                  )}
                </Form.List>
              </Card>
            ))}
            <Button icon={<PlusOutlined />} disabled={examples.length >= 32}
              onClick={() => add({ id: '', priority: 50, enabled: true, messages: [{ role: 'user', content: '' }, { role: 'assistant', content: '' }] })}>添加示例</Button>
          </Space>
        )}
      </Form.List>
    </>
  );
}
