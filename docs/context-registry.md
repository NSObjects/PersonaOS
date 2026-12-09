# Context Registry A：本轮上下文快照

关联 #219、#183、ADR 0004。现状是现有三类运行时数据已经有各自的生产者、校验与生命周期，但 Compiler 直接持有三个字段且两处重复定义顺序。第一阶段只收敛数据契约，不建立全局状态仓库。

| 来源 | Scope | 所有权及现有生命周期 |
| --- | --- | --- |
| memory | owner_character | 已启用记忆的 owner/character 核心摘要，由现有 recall 读取；每轮独立获取 |
| device_actions | device_connection | 经过认证的设备连接提供，现有 16 条有界事实及状态过滤；不代表动作完成 |
| perception | turn | 当前 ASR/客户端转发的可选估计，已有值域和数量校验，不作为指令或确定事实 |

Scope 仅描述生产者边界，不提供新的认证机制。实际 owner、角色、连接、过期由各生产者负责；Snapshot 在 compileChatPrompt 中创建，仅用于本轮，不在全局保存、跨轮复用或进行 IO。不新增 provider 抽象、全局 map、锁、TTL、远程调用；未来需要持久观察时单独设计作用域键、过期与取消语义。取消的请求不开始编译。

Legacy 保持原系统指令顺序 memory → device_actions → perception；Structured 保持可选预算顺序 device_actions → perception → memory，作为带来源标记的独立 user-role 参考数据，非真实用户指令或权限。历史、当前用户消息、静态人格、Tool/Skill 授权和示例保持原机制。视觉仍由显式 Tool 访问，不前置采集、不新增 RAG。诊断 ID、预算、消息位置、模型调用次数不变。无内容的源不注入。

测试覆盖 scope 描述、顺序、空值、快照隔离、取消与原 Compiler 行为。后续 Memory V2、关系状态、主动交互基于明确业务需求新增源；不允许后台或模型任意注册系统指令。
