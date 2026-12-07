# 设备动作与表情 Skill（#119）

## 已实现：资源与授权边界

复用现有能力资源、设备类型 Skill 选择和应用配置快照，无新增资源表或 Agent Tool。

设备执行 Skill 的 kind 为 skill，provider 为 device，reference 为 `action:<code>` 或 `expression:<code>`。code 允许 1–64 位小写 ASCII 字母、数字、下划线和连字符，首位须为字母或数字。每项资源只代表一个预定义指令，不允许附带任意参数、脚本、GPIO 或 MCP 方法。编码及实际物理映射由固件决定，不按角色或板型硬编码。后台填写合法引用不代表设备实际支持该指令。

在能力资源中新增设备执行 Skill，随后在设备类型选择并应用配置。普通 Agent Skill 保持原有加载机制；设备执行 Skill 不注册到 Eino Skill 加载工具。已应用、启用的 Skill 与连接设备明确声明的完整引用求交集，才是可执行白名单。无匹配时为空，不能使用设备自报能力扩大授权，也不能以管理员配置替代设备支持。

## 已实现：WebSocket 扩展协议基础

保持 V1 裸 Opus 音频协议不变。设备 hello 可选顶层 `device_skills` 数组，最多 128 个唯一合法引用（仍受原 4096 字节消息上限约束）。旧固件省略该字段，按原语音流程运行。服务端 hello 回显识别到的能力列表，仅确认协议识别，不代表后台授权。每轮必须重新与已应用 Skill 求交集。

候选执行消息（已定义服务端编码与 generation fence，尚未接入 Agent 调用）：

```json
{"session_id":"session","type":"skill","state":"execute","turn":7,"command_id":1,"reference":"expression:happy"}
```

设备 ACK：

```json
{"session_id":"session","type":"skill","state":"executed","turn":7,"command_id":1}
```

ACK state 可为 received、executed 或 rejected；received 可省略，终态不可覆盖。执行指令无额外参数，每轮最多 8 条；编号从 1 开始，不跨轮复用状态。ACK 必须匹配当前连接及仍有效轮次中成功发送的指令，重复、迟到、未知编号不影响新轮，不能将写入成功视为执行完成。ACK 不等待、不阻塞语音；本阶段记录有效 ACK 的结构化日志，暂未接入后台执行轨迹。固件尚未实现此扩展，服务端目前不会主动发出 Skill。

## 后续执行约束（待实现）

- 复用现有会话和 Agent 模型输出，不额外调用模型做动作决策，不将指令作为查询 Tool。
- 在单轮回复内将可朗读文本与设备指令分离，普通文本、TTS 和记忆不得包含控制标记。
- WebSocket 指令与 ACK 必须包含连接 session_id、轮次和指令标识；参数仅限已授权、已声明的引用。取消后不得发送旧轮指令，迟到 ACK 不得改变新轮状态。
- 表情使用固件已有的显示能力；物理动作只映射到固件明确实现的白名单。无扩展能力的设备继续语音对话，不发送未知控制消息。
- 首期只做有限的一次性动作/表情，明确与播放起点的时序。ACK 区分收到、执行结果；不能把 socket 写入成功当作设备执行成功。先模拟器验证，再做真机验证。
