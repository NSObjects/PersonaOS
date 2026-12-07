# PersonaOS 硬件协议基线

关联 #118、#119。实际硬件固件为 NSObjects/xiaozhi-esp32，源代码基线 71add1874812a780245acdae8581c1593fb6490a。本文是实现约束，不代表已支持或联调通过。

## 源码

- [WebSocket 实现](https://github.com/NSObjects/xiaozhi-esp32/blob/71add1874812a780245acdae8581c1593fb6490a/main/protocols/websocket_protocol.cc)
- [二进制结构](https://github.com/NSObjects/xiaozhi-esp32/blob/71add1874812a780245acdae8581c1593fb6490a/main/protocols/protocol.h)
- [监听/取消消息](https://github.com/NSObjects/xiaozhi-esp32/blob/71add1874812a780245acdae8581c1593fb6490a/main/protocols/protocol.cc)
- [设备状态机](https://github.com/NSObjects/xiaozhi-esp32/blob/71add1874812a780245acdae8581c1593fb6490a/main/application.cc)
- [音频帧参数](https://github.com/NSObjects/xiaozhi-esp32/blob/71add1874812a780245acdae8581c1593fb6490a/main/audio/audio_service.h)
- [配置发现](https://github.com/NSObjects/xiaozhi-esp32/blob/71add1874812a780245acdae8581c1593fb6490a/main/ota.cc)

## 配置和认证

固件通过 OTA URL 请求配置，解析 websocket 对象并保存 url、token、version 到 NVS。若同时返回 mqtt，应用优先选择 MQTT；Demo 仅返回 websocket。初期固定 version=1。PersonaOS 不实现 OTA 配置发现、激活或升级。连接地址由设备保存，服务端只监听固定路由，不生成或配置自己的公网 URL。

握手发送 Authorization: Bearer token、Protocol-Version、Device-Id (MAC)、Client-Id (UUID)。Client-Id 可能随 NVS 擦除而变化。MAC 和 UUID 都不是秘密，不得仅凭它们下发有效凭证。后台实例数字 ID 不应要求固件新增同名 header。独立凭证和 MAC 映射由后端校验；不得使用管理员身份模拟硬件身份。

## 消息与音频

| 方向 | 消息 | 处理 |
|---|---|---|
| 上行 | hello | 校验 transport=websocket、version、audio_params；识别可选 features |
| 下行 | hello | transport=websocket、session_id、实际下行 audio_params |
| 上行 | listen/start | mode=manual/auto/realtime；启动录音轮次 |
| 上行 | listen/stop | 手动结束输入 |
| 上行 | listen/detect | 唤醒词；可能先收到唤醒音频，不能当作普通对话录音 |
| 上行 | abort | 取消正在执行的轮次，禁止旧轮继续发音频 |
| 下行 | stt | 用户识别文本 |
| 下行 | tts/start | 设备进入 Speaking |
| 下行 | tts/sentence_start | 当前朗读文本 |
| 下行 | binary | Opus packet |
| 下行 | tts/stop | 设备结束 Speaking |
| 下行 | llm/emotion | 表情（#119） |

固件 hello 默认上行 Opus 16kHz、mono、60ms。v1 每个 binary message 是一个裸 Opus packet，不是 Ogg。v2 header 16 bytes: version u16, type u16, reserved u32, timestamp u32, payload_size u32；v3 header 4 bytes: type u8, reserved u8, payload_size u16。多字节字段网络字节序。初期 v1，其他版本未实现则拒绝，不猜测帧格式。

网页现有 Ogg/WebM 输入和 Ogg TTS 输出不能直接接硬件。必须验证裸包封装/拆包、真实包时长、采样率及播放节奏，必要时转码。默认下行 24kHz/60ms 是固件初始值而非已协商值。先发送 tts/start，考虑固件异步状态切换及解码队列；尾音和取消需实测。固件 auto 模式 VAD 事件只更新 LED，服务端需判断语音结束，不能仅等待 listen/stop。realtime/AEC 单独验证。

## 验收边界

保留现有 Eino、go-speech、后台角色和型号配置，适配 transport，不新增第二套 Agent。设备会话及记忆与管理员隔离。模拟器按真实固件消息顺序测试认证、hello、manual/auto、音频、取消和重连；真实设备验证另记录。设备 MCP 与 Agent MCP 是不同边界，当前不引入 Agent MCP；设备动作如需 MCP 仅在 #119 评估协议桥接。

## Demo 实机接入

PersonaOS 只监听现有 HTTP 服务的 `GET /api/device/ws`，不配置自己的公网 WebSocket URL，不提供 OTA 路由或要求额外环境变量。

固件继续使用原生 OTA 流程。编译阶段通过 `CONFIG_OTA_URL` 设置 OTA 服务地址；启动时由该 OTA 服务提供 `websocket.url`、`websocket.version` 和安全预配的设备凭证（或保留 NVS 中的 `websocket.token`），不返回 mqtt 对象。OTA 地址与 WebSocket 地址是两个不同的地址，WebSocket 地址指向实际部署的 PersonaOS 固定路由。公网部署使用 HTTPS/WSS。

1. 后台应用设备类型的角色与音色配置。
2. 创建设备实例，录入真实 MAC 并保存一次性展示的独立 token。
3. 将连接地址及凭证通过现有 OTA/安全预配流程提供给固件。不得仅凭 MAC 签发或查询 token。
4. 固件连接 PersonaOS 后完成认证和语音会话。

当前尚未验收具体 OTA/预配流程及真实硬件连接；PersonaOS 不负责其实现。已初始化的 PersonaOS 环境需执行项目现有 access authorization upgrade 同步设备实例菜单及权限。

当前下行按 24kHz 解码、60ms 帧发送，发送时钟按水位领先设备播放时钟：领先低于 10 帧（600ms）时以 2x 间隔填充，达标后回到 1x，`tts/start` 后先发 3 帧 lead 等待固件主任务切换 Speaking，末包后等待 6 帧 tail 覆盖固件解码队列排空。水位上限保持在固件 20 帧解码队列容量内，避免 `PushPacketToDecodeQueue` 静默丢包。回合失败（provider 或运行时错误）在已发音频排空后以 `tts/stop` 收尾并保持连接，固件播完已入队音频后回到监听，下一轮唤醒继续同一会话；只有设备授权失败才断连。真实 Seed-TTS 连续合成探针已收到 111 个 20ms 包（2220ms），首次 Flush 探针失败；增加在完整 EOS/BOS 边界接受后续 Ogg 逻辑流的兼容处理后，真实探针两项均通过：连续合成 111 包（2220ms），Flush 合成 122 包（2440ms）。见 [真实探针运行 #47047683374](https://github.com/NSObjects/PersonaOS/actions/runs/47047683374)。本次未验证克隆音色。相关 CI 为 Device Seed playback (paid)，不在普通单元测试中调用付费服务。真机卡顿排查看设备轨迹的 `downlink_starves` 与 `downlink_starve_max_ms`：接近 1200ms 的供给间隙即固件缓冲耗尽的 audible stutter 证据。真实 ESP32 解码、流切换和尾音仍需独立验收。连接内多轮上下文沿用 Agent 的 5000/4000 字符高/低水位裁剪，仅成功完成的轮次进入历史。断开后不恢复历史，不启用管理员长期记忆。realtime/AEC、表情和硬件动作仍在后续范围。

## 共用会话执行核心

设备语音回复连续 45 秒没有模型文本、TTS 输入或输出、下行音频帧发送进展时结束本轮。只要持续有进展，回复无固定总时长，也不按 PCM 累计字节数截断。超时后，服务端发送已排队的完整 Opus 帧，再以 `tts/stop` 收尾。

网页与设备在识别文本进入 Agent 后共用 `conversationSession` / `ConversationTurn`，统一管理服务端历史、单轮运行、取消、事件序列和成功提交。设备只保留小智协议所需的录音/播放 generation fence；`RunWithDelivery` 在成功写出终止事件后提交历史，不代表已获得硬件播放完成 ACK。设备会话为连接私有，不冒用管理员身份，不启用管理员长期记忆。设备仍采用 Raw Opus WebSocket；网页仍采用现有录音与 NDJSON 适配，Ogg/WebM 和设备 Raw Opus 在转换为 Ogg 页流后统一进入 `recognizeOpusSource`，共用 ASR 收发、异常诊断和结束处理；`StreamReply` 自行取得统一的语音和 Agent 运行时快照。网页流式 Opus 对话通过受管理的同源 `/api/demo/voice/live` WebSocket 入口，在录音开始前预留会话轮次，和小智统一执行 `ConversationTurn.RunSpeech`，覆盖 ASR、输入确认、Agent/TTS、取消及终止；非 Opus 供应商保留兼容路径，文本对话仍使用原有接口。网页每轮重新连接，设备保持长连接。固件不在本轮修改。
