# Character Profile 与 Prompt Compiler 架构

状态：Proposed（2026-12-09）
关联：#undefined、#122、#139、#119、#120
基线：PersonaOS 19342326bbe984bfeffb1cdedece5a7b01e36b53，Eino v0.9.23（35480319）。

## 目标与非目标

角色能力完整性优先，配置便利性后续优化。角色的身份、人格、行为、语言、场景、认知范围、示例对话与开场可独立维护；不为了结构化而拆分心理属性。保留单主 Agent、Responses API、Agentic RAG、MySQL + Redis、现有语音及设备控制协议。不增加普通轮次在线 LLM、Embedding、视觉或网络调用。角色不是权限主体；知识库、音色、Tool、Skill 仍由设备类型发布快照授权。角色核心定义不能被记忆或用户对话自动修改。

## 源码依据及取舍

- [SillyTavern staging c96a1d0](https://github.com/SillyTavern/SillyTavern/blob/c96a1d0/public/scripts/openai.js)：populateDialogueExamples 按完整对话检查预算，prepareOpenAIMessages 预留输出；借鉴职责与预算，不复制任意注入排序或 World Info 触发引擎。
- [Character Card V3 f3a86af](https://github.com/kwaroran/character-card-spec-v3/blob/f3a86af/SPEC_V3.md)：自然语言 description/personality/scenario、greetings、examples；仅作为未来交换格式，不将其 system_prompt 或 extensions 视为平台授权。
- [AIRI 265c15c](https://github.com/moeru-ai/airi/blob/265c15c/packages/stage-ui/src/stores/modules/airi-card.ts)：resolveSystemPrompt 拼接角色定义，位置敏感字段另处理。[Context Registry](https://github.com/moeru-ai/airi/blob/265c15c/packages/core-agent/src/runtime/context-registry.ts) 与 [context-prompt](https://github.com/moeru-ai/airi/blob/265c15c/packages/core-agent/src/messages/context-prompt.ts) 区分动态上下文快照；[memory tools](https://github.com/moeru-ai/airi/blob/265c15c/packages/stage-ui/src/tools/memory.ts) 独立条目读写。借鉴来源隔离，不照搬每轮完整记忆索引、同步记忆写工具或全局可变角色。
- [Letta Code 9a60a23](https://github.com/letta-ai/letta-code/blob/9a60a23/src/agent/prompts/letta_local_memfs.md)：核心与外部记忆、后台反思；不允许 Agent 自行改写 IP 角色核心定义，不引入 MemFS/Git。
- [Generative Agents fe05a71](https://github.com/joonspk-research/generative_agents/blob/fe05a71/reverie/backend_server/persona/cognitive_modules/retrieve.py)：相关性、时效、重要性排序；仅在历史记忆实际需要时评估，不引入持续规划。
- [Inworld 公开模板 4cbedeb](https://github.com/inworld-ai/voice-agent-node/blob/4cbedeb/server/components/nodes/state_update_node.ts)：连接会话状态与请求构建分离；公开模板不能证明闭源 SDK 的心理状态机制。
- [Eino v0.9.23](https://github.com/cloudwego/eino/blob/35480319ee8f6f75f612b4dce0bd5f4747b37730/adk/chatmodel.go)：AgenticMessage 默认输入构造先放 Instruction 的 SystemAgenticMessage，再追加 input.Messages；保留原生 Tool/Skill 循环。不能假设存在 developer role，亦不需要新 SDK。以上为关键源码审查，未运行第三方系统或完成性能对照。

## 角色定义契约

Character 保留 ID/Code/Name/Description（后台说明，不参与人格注入）、Persona（旧版）、Profile（可空）、Revision（编辑并发控制）。Profile 的 SchemaVersion 初始为 1，与 Character 编辑 Revision 和设备发布 Version 独立。

Profile: identity（身份、自我认知）、personality（性格价值观）、behavior（行为原则）、speech_style（表达习惯）、scenario（默认互动背景）、awareness（认知边界）、instructions（补充角色指令），均为自然语言字符串；greetings 为候选开场列表；examples 为有稳定 ID、场景说明、启用状态、优先级、完整 user/assistant 消息序列的多轮示例。核心 identity 必填，其余按需；Name 仍为角色唯一显示身份，不能定义另一套名称来源。示例不是历史、命令或事实证据，不能执行示例中的控制标记。开场只在显式初始化场景使用，不每轮注入，也不在普通新会话自动播音；真机主动播报另行设计。

存储：复用 characters，新增可空 JSON profile 与 revision，Go 强类型校验；不拆人格属性表，不新增角色知识绑定，不在第一阶段构建独立角色历史版本表。现有设备快照仍为当前已应用版本（不是已经实现历史版本恢复）。编辑仅改草稿；应用时复制完整 Profile。发布前检查字节和 rune 上限、UTF-8、schema version、示例 ID 唯一、角色序列、完整性和总预算。拒绝未知版本；不静默丢字段。初始结构化角色常驻定义预算 3000 rune、示例预算 1500 rune、场景 500 rune 为待验收默认值，不是 tokenizer 结果；存储另设安全字节上限。示例按优先级及稳定 ID 确定性选择，整组纳入，不足跳过，不能截断半轮。

### 兼容、写入与发布

- profile 缺失：旧 Persona 仍为唯一角色指令；第一阶段保持旧角色完整提示词、原有 16000 字节约束和模型调用行为，不用新预算截断旧数据。
- profile 存在：结构化 Profile 为唯一运行时定义；不得同时拼接旧 Persona。旧值保留用于迁移参考，不将渲染结果作为第二份可编辑数据。通过显式迁移操作人工确认转换，不自动猜测旧文本含义。
- 旧 CRUD 更新未携带 profile 时保留已有 profile；结构化角色编辑必须携带 expected_revision，旧客户端不能悄悄覆盖或降级已有 profile；显式降级操作暂不开放。并发修改用 SQL 条件 revision 原子更新并返回冲突；仅应用配置后生效。
- NewCharacter/validatePublishIdentity 必须保留并校验 profile，Character.Clone 深拷贝嵌套示例消息及开场，PublishedDeviceConfig.Clone 调用它。MySQL、内存适配器及 JSON 快照反序列化统一遵守契约。旧快照缺少字段时可读，非法新版快照显式失败；兼容升级不删除旧列或旧快照。
- RBAC 复用角色写权限，记录编辑审计；后台列表只展示必要摘要，详情完整编辑。预览使用同一编译器，仅展示静态角色定义、示例选择和预算，不读取其他用户记忆、凭据或运行时控制权限。实际保存和应用配置是两个操作。

## Prompt Compiler

采用确定性、无 IO 的纯构建组件，输出 Instruction、AgenticMessage 输入及区块预算诊断；不重复实现 Eino runner。调用方先固定本轮已发布配置、权限集合、历史、记忆与感知。区块 ID、来源、角色语义、优先级和必要性由代码定义，暂不暴露任意排序/覆盖给用户。避免过早抽象通用插件引擎。

1. 平台系统指令（工具调用、知识证据、隐私、输出限制）与受信任的角色静态定义；保留知识检索先于未知判断、设备控制授权与朗读规则。角色自定义指令不能改变硬授权。
2. 实际能力指令由现有 control.Capabilities 生成，Tool Schema 和 Skill 继续原生注册，不能由 Profile 伪造。
3. 示例作为明确标注的示范材料，不进入真实会话、归档、记忆、设备事件；第一版可在 Instruction 中以隔离区块渲染完整示例，不直接冒充实际 user/assistant 消息。是否改用原生多消息 few-shot 由真实 Responses 适配器对照验证。
4. 记忆、实时感知、动作历史属于运行时数据，不是平台指令；结构化转义并明确来源与不可信边界。现有 legacy 拼接行为先保留，逐项验证新的数据区块消息位置；不依靠分隔符防止注入，权限仍在执行器强制。
5. 最近历史及当前用户输入保留原生消息语义。不能裁剪当前输入、必要平台/能力/人格约束或拆断对话轮次。保留输出、工具 schema 和工具循环的安全余量；预算不可满足时显式错误或按确定性规则省略可选块，不能默默删除必需指令。实际模型 Usage 用于校准；字符预算只是估算，不宣称精确 token 限制。
6. 记录区块 ID、字符/字节数、所选/省略示例、配置版本及可用 usage；默认不扩大日志中的用户记忆/完整 prompt/密钥暴露。无随机字段的静态编译结果可按发布版本和编译器版本缓存；不缓存用户动态上下文或执行权限。

第一阶段不开放任意 system prompt 位置，避免对 Eino 默认输入及 Skill middleware 的覆盖语义作未经验证的假设。先使用 fake AgenticModel 记录真实接收到的消息及 tools，验证编译结果、工具循环、流式和取消行为；再小规模付费对照验证。

## 后续运行时能力

- Context Registry：按可信来源与 owner/character/session/device connection/turn 作用域提供有限快照；明确过期、取消、来源和权限，不隐式调用模型或外部服务。先接入已有感知和动作历史，视觉仍显式 Tool。
- Memory V2：保持 opt-in 与 OwnerID+CharacterID，现有 Stable/Dynamic 核心摘要、原始归档、独立记忆条目；复用异步整理，按需 recall_memory。MySQL 权威、Redis 可重建索引；清除/删除必须同步阻断召回和旧任务写回。更新事实时保留来源与时间，禁止自动改变人格。无新数据不整理，失败不立刻重试。
- 状态：优先利用会话历史和已观测事实，仅针对实测连续性不足建模。取消后不提交未完成状态；已提交设备副作用仍以 ACK/真实状态为准。
- 主动交互：确定性事件、冷却和用户授权，单主 Agent 响应；不默认新增持续 LLM 轮询或每轮情绪模型。

## 实施与验收

A. ADR 审核；B. 领域模型、持久化、CRUD、发布/Clone 与兼容测试；C. 纯编译器、现有 runChat 接入及 fake model 请求等价回归；D. 后台表单与静态预览；E. 角色效果评测（至少两个差异明显的角色，同一组场景，另设长对话、知识、未知事实、工具/记忆/表达）。工程 CI 覆盖迁移、旧快照读取、并发、深拷贝、预算、消息边界、授权、普通对话无新增调用、语音控制与取消。付费测试独立运行，以真实请求 usage、首文本/首音频及 P50/P95 为对照，人工评审语言、人格、沉浸感。不能因自然语言差异把全部功能判为失败，也不能将事实错误作为质量警告放过。后续 Context Registry、Memory V2、State 与主动交互分别立项。当前 ADR 仅设计，不修改运行时代码。
