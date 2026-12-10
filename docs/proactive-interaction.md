# 主动交互 Demo：阶段 A

关联 #234。只复用进程内 ConversationSessions 与单轮 reservation，不建立定时任务、Redis、状态库、额外 Agent。暂未暴露 HTTP、UI、真实模型或真机主动发言。

准入由调用方显式开启请求、已有认证 owner/role/session、服务端 pinned device type/character ID、最新已成功完成且有用户文本及回复的正常轮次共同决定。空闲至少 60s 且会话未超时，不能与录音/生成并发，事件必须对应上一用户轮次编号。现有 turn number 增量原子消费机会；失败、取消、no-op、重复事件都不会重新触发，新的成功用户轮才重新允许。未成功的用户尝试也会使旧事件失效。普通会话不受限；前端未来需要先取消主动请求再提交用户输入。没有新会话或服务器轮询。

内部 origin=idle_follow_up；没有用户文本或 Remember 标志。终止交付前再次验证角色绑定、禁止 memory_queued 和设备副作用结果，回复最多 200 Unicode 字符，允许空回复表示 no-op。未来阶段 B 必须在模型调用前再次检查实际角色、禁止 Tool/Skill、保证没有记忆写入，不能只依赖终止验证。成功交付的主动回复作为 assistant 消息追加；无假 user 消息。短期历史仍使用 5000/4000 Rune 水位；结构化编译按 user + 一组 assistant 的完整片段选取。无新增常规对话 Prompt 文本、外部 IO、持久化或协议更改（会话事件仅主动轮额外 origin 字段）。测试覆盖未开启、过早、错误 actor/角色/设备、并发、重复、失败/取消/no-op、后续正常轮重新触发、预算。

仍待 B：固定事件指令与实际 Eino 回复、HTTP 流式终止交付确认，明确不执行工具/动作且不写长期记忆；C：网页默认关闭开关与可取消空闲计时器；D：真机评估。首次不做固定开场、主动语音、无人在场推断或关系评分。

## 阶段 B：单次实际生成和受管 API

POST /api/demo/sessions/:id/idle-follow-up，JSON device_type_id、after_turn（十进制字符串）、enabled=true。认证和既有设备类型读权限；先固定 Agent 与已发布配置，然后调用阶段 A 准入（same character ID）；不读取客户端历史/角色/自由 prompt。正常会话成功响应增加 session_turn（精确字符串）用于事件关联。仅 HTTP NDJSON 文本；使用现有 runTrajectoryFrames 终止交付确认，输出成功写出并 Flush 后才提交主动消息，非浏览器实际展示 ACK。失败/取消不重试。客户端必须先取消主动请求再提交用户轮；C 尚未实现。

使用同一 runChat/Eino Agent/Prompt Compiler，将实际角色定义和近期历史保留，主动轮专用固定事件与指令区分系统事件和用户发言；Eino 最终 user-role 传输槽明确标记服务端事件，不是用户事实、历史或记忆输入。无 Tool、Skill、RAG、长期记忆读取或写入、感知及设备动作；首次只依靠近期会话，不使用长期记忆。仅一次非流式模型生成，避免内部 no-op 标记流式暴露。精确 NO_FOLLOW_UP 标记转换为 Reply 空字符串，无历史追加，超过 200 Unicode 字符或无效结果拒绝。轨迹仍为管理员诊断数据；不在 UI 展示 marker。实际模型、浏览器和真机待验收。
