import { PlusOutlined } from '@ant-design/icons';
import {
  type ActionType, ModalForm, PageContainer, type ProColumns, ProFormSelect, ProFormText, ProTable,
} from '@ant-design/pro-components';
import { useAccess } from '@umijs/max';
import { Alert, Button, message, Modal, Popconfirm, Typography } from 'antd';
import React, { useEffect, useRef, useState } from 'react';
import {
  type DeviceInstance, type DeviceType, type ProvisionedDevice,
  listDeviceInstances, listDeviceTypes, provisionDeviceInstance, reissueDeviceInstance, revokeDeviceInstance,
} from '@/services/admin';
import DeviceTracePanel from './agentdemo/DeviceTracePanel';
import DeviceVisionPanel from './DeviceVisionPanel';

const DeviceInstances: React.FC = () => {
  const access = useAccess();
  const actionRef = useRef<ActionType | undefined>(undefined);
  const [types, setTypes] = useState<DeviceType[]>([]);
  const [open, setOpen] = useState(false);
  const [reissue, setReissue] = useState<DeviceInstance>();
  const [traceDevice, setTraceDevice] = useState<DeviceInstance>();
  const [visionDevice, setVisionDevice] = useState<DeviceInstance>();
  const [credential, setCredential] = useState<ProvisionedDevice>();

  useEffect(() => {
    if (access.canDeviceTypeRead) {
      void listDeviceTypes().then(setTypes).catch(() => setTypes([]));
    } else {
      setTypes([]);
    }
  }, [access.canDeviceTypeRead]);

  const columns: ProColumns<DeviceInstance>[] = [
    { title: '设备 ID', dataIndex: 'id' },
    { title: 'MAC 地址', dataIndex: 'mac' },
    { title: '设备型号', dataIndex: 'device_type_id',
      render: (_, item) => types.find((type) => type.id === item.device_type_id)?.name ?? ('#' + item.device_type_id) },
    { title: '状态', dataIndex: 'enabled', render: (_, item) => item.enabled ? '启用' : '停用' },
    { title: '创建时间', dataIndex: 'created_at', valueType: 'dateTime' },
    { title: '操作', valueType: 'option', render: (_, item) => [
      <Button key="trace" type="link" size="small" onClick={() => setTraceDevice(item)}>执行轨迹</Button>,
      <Button key="vision" type="link" size="small" onClick={() => setVisionDevice(item)}>视觉预览</Button>,
      ...(access.canDeviceInstanceDelete && item.enabled ? [
        <Popconfirm key="revoke" title="停用设备" description="停用后设备凭证将失效。"
          onConfirm={async () => {
            await revokeDeviceInstance(item.id);
            message.success('设备已停用');
            actionRef.current?.reload();
          }}>
          <Button type="link" danger size="small">停用</Button>
        </Popconfirm>,
      ] : !item.enabled && item.mac && access.canDeviceInstanceCreate && access.canDeviceTypeRead ? [
        <Button key="reissue" type="link" size="small" onClick={() => setReissue(item)}>重新签发</Button>,
      ] : []),
    ] },
  ];

  return (
    <PageContainer title="设备实例">
      <ProTable<DeviceInstance> rowKey="id" actionRef={actionRef} columns={columns}
        search={false} pagination={false}
        request={async () => {
          const data = await listDeviceInstances();
          return { data, success: true, total: data.length };
        }}
        toolBarRender={() => access.canDeviceInstanceCreate && access.canDeviceTypeRead ? [
          <Button key="create" type="primary" icon={<PlusOutlined />} onClick={() => setOpen(true)}>
            创建设备
          </Button>,
        ] : []}
      />
      <ModalForm<{ device_type_id: number; mac: string }> title="创建设备" open={open}
        onOpenChange={setOpen} modalProps={{ destroyOnHidden: true }}
        onFinish={async (values) => {
          const result = await provisionDeviceInstance(values.device_type_id, values.mac);
          setCredential(result);
          actionRef.current?.reload();
          return true;
        }}>
        <ProFormText name="mac" label="设备 MAC 地址" placeholder="aa:bb:cc:dd:ee:ff"
          rules={[{ required: true, message: '请输入设备 MAC 地址' },
            { pattern: /^(?:[0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$/, message: '请输入 6 字节 MAC 地址' }]} />
        <ProFormSelect name="device_type_id" label="设备类型"
          options={types.map((item) => ({ label: item.name + ' (' + item.code + ')', value: item.id }))}
          rules={[{ required: true, message: '请选择设备类型' }]} />
      </ModalForm>
      {reissue && <ModalForm<{ device_type_id: number }> title="重新签发设备凭证" open
        initialValues={{ device_type_id: reissue.device_type_id }}
        onOpenChange={(visible) => { if (!visible) setReissue(undefined); }}
        modalProps={{ destroyOnHidden: true }}
        onFinish={async (values) => {
          const result = await reissueDeviceInstance(reissue.id, values.device_type_id);
          setReissue(undefined);
          setCredential(result);
          actionRef.current?.reload();
          return true;
        }}>
        <Alert type="warning" showIcon message="重新启用设备并签发新凭证，旧凭证不可恢复。" />
        <ProFormSelect name="device_type_id" label="设备类型"
          options={types.map((item) => ({ label: item.name + ' (' + item.code + ')', value: item.id }))}
          rules={[{ required: true, message: '请选择设备类型' }]} />
      </ModalForm>}
      {traceDevice && <DeviceTracePanel device={traceDevice} onClose={() => setTraceDevice(undefined)} />}
      {visionDevice && <DeviceVisionPanel key={visionDevice.id} device={visionDevice} onClose={() => setVisionDevice(undefined)} />}
      <Modal title="设备凭证" open={Boolean(credential)} onCancel={() => setCredential(undefined)}
        onOk={() => setCredential(undefined)} okText="已保存" cancelButtonProps={{ style: { display: 'none' } }}
        maskClosable={false} destroyOnHidden>
        {credential && <>
          <Alert type="warning" showIcon message="凭证仅展示一次，请安全保存并配置到设备。关闭后无法再次查看。" />
          <Typography.Paragraph copyable={{ text: String(credential.device.id) }}>
            设备 ID：{credential.device.id}
          </Typography.Paragraph>
          <Typography.Paragraph copyable={{ text: credential.token }}>
            {credential.token}
          </Typography.Paragraph>
        </>}
      </Modal>
    </PageContainer>
  );
};

export default DeviceInstances;
