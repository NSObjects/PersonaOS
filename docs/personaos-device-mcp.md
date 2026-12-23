# PersonaOS 设备 MCP 工具

设备在 WebSocket 会话建立后通过原生 MCP `initialize` 和 `tools/list` 发布工具目录。目录完整发现后，当前已认证设备会话把每个工具直接注册为本轮 Agent 的 Eino Tool。

工具名称、描述和 `inputSchema` 来自设备。Agent 生成的参数直接经过 MCP 边界校验，再以 `tools/call` 发给同一设备连接。设备返回的 MCP result 会作为工具结果回到 Agent，普通 Web Agent 不会看到设备工具。

设备 MCP 工具不需要在后台创建或发布一个特殊 Skill，也不依赖固定的 `action:<code>` 绑定。设备在线能力由当前连接的 `tools/list` 决定，设备离线或未完成发现时不会注入工具。

MCP 返回表示协议层结果。它可以说明设备接受、拒绝或返回了错误，不能单独证明物理动作已经完成。每个调用使用连接内唯一的 RPC ID，并受当前设备轮次的 context、超时和断连清理约束。
