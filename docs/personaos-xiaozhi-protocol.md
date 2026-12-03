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

固件通过 OTA URL 请求配置，解析 websocket 对象并保存 url、token、version 到 NVS。若同时返回 mqtt，应用优先选择 MQTT；Demo 仅返回 websocket。初期固定 version=1。仅复用配置发现，不实现 OTA 升级。URL 必须是部署端配置的可信地址，不能由不可信 Host 生成。

握手发送 Authorization: Bearer token、Protocol-Version、Device-Id (MAC)、Client-Id (UUID)。Client-Id 可能随 NVS 擦除而变化。MAC 和 UUID 都不是秘密，不得仅凭它们下发有效凭证。后台实例数字 ID 不应要求固件新增同名 header。独立凭证和 MAC 映射由后端校验；需另行落实安全预配或配对机制。不得使用管理员身份模拟硬件身份。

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
