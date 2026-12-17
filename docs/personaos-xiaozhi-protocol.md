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

固件通过 OTA URL 请求配置，解析 websocket 对象并保存 url、token、version 到 NVS。若同时返回 mqtt，应用优先选择 MQTT；Demo 使用 WebSocket，初期固定 version=1。成功的 OTA 响应同时返回根字段 `server_time.timestamp`，以 Unix 毫秒为单位。固件用它初始化系统时钟。PersonaOS 提供 OTA 配置发现。配对成功后，固件直接保存 WebSocket 配置。固件升级和小智激活流程由部署方另行管理。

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

设备上行的 16 kHz Opus 包会封装成 Ogg 后送给 ASR。设备下行独立向 TTS 请求 24 kHz 单声道 PCM，服务端将其编码为 60 ms 裸 Opus 包，并在 WebSocket hello 中宣告相同的时长。发出 `tts/start` 后预送两个 Opus 包，其余包按 60 ms 播放时钟发送，发完后等待末尾音频播放，再发送 `tts/stop`。TTS 和下行发送之间使用有界队列。固件 auto 模式 VAD 事件只更新 LED，服务端需判断语音结束。`realtime` 模式下设备保持 AEC 和麦克风采集，服务端过滤与本轮播报匹配的识别片段，其余语音可以打断。固件发来的 `abort` 同样会取消正在进行的识别与播报。

## 验收边界

保留现有 Eino、go-speech、后台角色和型号配置，适配 transport，不新增第二套 Agent。设备会话及记忆与管理员隔离。模拟器按真实固件消息顺序测试认证、hello、manual/auto、音频、取消和重连；真实设备验证另记录。设备 MCP 与 Agent MCP 是不同边界，当前不引入 Agent MCP；设备动作如需 MCP 仅在 #119 评估协议桥接。

原生设备 MCP 发现由连接 reader 驱动，每个 initialize/tools/list 请求拥有独立的 5 秒响应期限，最多 16 页、128 个工具；仅完整目录可以发布。超时在收到下一条消息时清理，不改变语音 socket 的读期限。同一会话内格式错误的 RPC payload 被丢弃，不关联动作、不发布目录；跨会话或超限的外层消息仍拒绝。动作响应未知时不自动重发。发现失败后本连接不自动重试。

## Demo 实机接入

在同一台电脑的两个终端分别启动后端和管理页。以下命令均从仓库根目录执行，将示例 IP 替换为电脑的局域网 IPv4。板端 OTA 地址为 `http://192.168.1.125:9322/api/device/ota`。

```sh
ECHO_ADMIN_SYSTEM_PORT=192.168.1.125:9322 \
ECHO_ADMIN_DEVICE_OTA_WEBSOCKET_URL=ws://192.168.1.125:9322/api/device/ws \
make run
```

```sh
ECHO_ADMIN_WEB_API_TARGET=http://192.168.1.125:9322 npm --prefix web run dev
```

访问 `http://127.0.0.1:8000/api/ready` 检查前端代理和后端。打开「设备类型」中的「能力草稿」，在已声明摄像头的型号上设置「视觉采集」，保存后点击「应用配置」。在「设备实例」查看在线状态和视觉预览。

### OTA 自动配对

1. 在后台应用默认设备型号的角色与音色配置。型号 ID 使用后台记录的数字 ID。
2. 设置 `device_ota` 的默认型号、WebSocket 地址和密钥。详见[服务端配置](../configs/README.md#设备-ota-自动配对)。
3. 将 `https://persona.example/api/device/ota?code=<配对码>` 填入固件的 `CONFIG_OTA_URL`，或通过设备已有的自定义 OTA 设置覆盖。本机启用免配对码后，地址可改为 `http://<本机私有 IP>:<端口>/api/device/ota`。固件请求携带的 `Device-Id`（MAC）和 `Client-Id`（NVS 保存的 UUID）会自动用于登记。
4. 首次有效请求创建并绑定设备实例，直接返回 `websocket.url`、`websocket.version` 和 `websocket.token`。固件随后连接 `GET /api/device/ws`。

同一个板子重试会拿到相同的凭证。修改默认型号只影响新设备。已停用或已由后台重签的设备无法通过 OTA 取回旧凭证。原先手动签发的设备继续使用其已保存的凭证。保留 NVS 可以让固件重用原来的客户端 UUID。

### 手动签发凭据

1. 后台应用设备类型的角色与音色配置。
2. 创建设备实例，录入真实 MAC 并保存一次性展示的独立 token。
3. 将连接地址及凭证通过现有 OTA/安全预配流程提供给固件。不得仅凭 MAC 签发或查询 token。
4. 固件连接 PersonaOS 后完成认证和语音会话。

本机 OTA 和 Korvo2 的实测记录见[真机验收记录](device-voice-baseline.md)。已初始化的 PersonaOS 环境需执行项目现有 access authorization upgrade 同步设备实例菜单及权限。

当前下行按 24kHz 解码、60ms 帧发送，发送以单一服务端预计播放结束时间调度，初始实验基线为最多两帧（120ms，包含下一帧）的预计余量。每次成功下发后按 max(旧结束时间, 实际发送完成时间) + 60ms 更新；供给恢复后仅补足该余量，不追赶已经错过的时间点，首次有效语音文本提交 TTS 前发送一次 `tts/start`，利用合成时间让固件主任务切换 Speaking；首个完整 Opus 包可用即发送，不再固定等待 180ms 或等待第二帧。直接提供 PCM 的测试替身在首包前补发 Start。纯控制无语音文本或音频时仍不发 Start，沿用终止 Stop。原生协议没有 Speaking Ready ACK，极快首包场景仍需真机验收；不修改固件。末包后仍等待预计播放结束加 6 帧 tail，取消代际隔离、有界队列和正常收尾不变。120ms 只是实验基线，不是设备实际水位，真机需比较首音、卡顿和打断表现后确定。回合失败（provider 或运行时错误）在已发音频排空后以 `tts/stop` 收尾并保持连接，固件播完已入队音频后回到监听，下一轮唤醒继续同一会话；只有设备授权失败才断连。真实 Seed-TTS 连续合成探针已收到 111 个 20ms 包（2220ms），首次 Flush 探针失败；增加在完整 EOS/BOS 边界接受后续 Ogg 逻辑流的兼容处理后，真实探针两项均通过：连续合成 111 包（2220ms），Flush 合成 122 包（2440ms）。见 [真实探针运行 #47047683374](https://github.com/NSObjects/PersonaOS/actions/runs/47047683374)。本次未验证克隆音色。相关 CI 为 Device Seed playback (paid)，不在普通单元测试中调用付费服务。真机卡顿排查看设备轨迹的 `downlink_starves` 与 `downlink_starve_max_ms`：这些值仅统计下游等待源包的时间，不包含主动发送调度与 socket 写入等待；结合 `downlink_estimated_playout_gap_ms` 和真实录音判断卡顿，不作为设备实际播放证明。真实 ESP32 解码、流切换和尾音仍需独立验收。连接内多轮上下文沿用 Agent 的 5000/4000 字符高/低水位裁剪，仅成功完成的轮次进入历史。断开后不恢复历史，不启用管理员长期记忆。realtime/AEC、表情和硬件动作仍在后续范围。

## 共用会话执行核心

设备语音回复连续 45 秒没有模型文本、TTS 输入或输出、下行音频帧发送进展时结束本轮。只要持续有进展，回复无固定总时长，也不按 PCM 累计字节数截断。超时后，服务端发送已排队的完整 Opus 帧，再以 `tts/stop` 收尾。

网页与设备在识别文本进入 Agent 后共用 `conversationSession` / `ConversationTurn`，统一管理服务端历史、单轮运行、取消、事件序列和成功提交。设备只保留小智协议所需的录音/播放 generation fence；`RunWithDelivery` 在成功写出终止事件后提交历史，不代表已获得硬件播放完成 ACK。设备会话为连接私有，不冒用管理员身份，不启用管理员长期记忆。设备仍采用 Raw Opus WebSocket；网页仍采用现有录音与 NDJSON 适配，Ogg/WebM 和设备 Raw Opus 在转换为 Ogg 页流后统一进入 `recognizeOpusSource`，共用 ASR 收发、异常诊断和结束处理；`StreamReply` 自行取得统一的语音和 Agent 运行时快照。网页流式 Opus 对话通过受管理的同源 `/api/demo/voice/live` WebSocket 入口，在录音开始前预留会话轮次。小智设备则在设备 generation fence 下独立执行 ASR 和 TTS 连接预热，不等待上一轮 Agent 清理；识别完成后才预留共享会话轮次，并把已取得的识别结果交给同一个 `ConversationTurn.RunSpeech` 完成输入确认、Agent/TTS、取消及终止，不重复执行 ASR。未完成识别的设备轮次仍由设备 trace 记录，不占用 Agent 历史。非 Opus 供应商保留兼容路径，文本对话仍使用原有接口。网页每轮重新连接，设备保持长连接。固件不在本轮修改。


## Device Session V2 可选协议（#205 / #120）

本节为可选设备长连接协议。继续使用 wire version=1、相同认证、音频参数、MCP 和 Skill；旧 hello/语音模式不变。设备 hello 可声明 `features.device_session_v2` 与 `features.vision_jpeg`，仅收到服务端明确回显的 capability 才可使用；vision_jpeg 依赖双方 device_session_v2。服务端在相应生命周期和视觉运行时可用之前不得回显能力或 OTA 提示。

| 方向 | type / state | 字段（均含当前 session_id） |
|---|---|---|
| 上行 | heartbeat（无 state） | seq（正整数，连接内递增） |
| 下行 | heartbeat / ack | 原 seq |
| 上行 | conversation / start | request_id，不带 conversation_id |
| 下行 | conversation / started | request_id、服务端生成 conversation_id |
| 上行 | conversation / end | request_id、当前 conversation_id |
| 下行 | conversation / ended | request_id、已结束的 conversation_id |
| 下行 | conversation / end_requested | conversation_id、reason=idle/recognition_failed/busy（无 request_id） |
| 下行 | vision / config | revision、enabled、interval_ms、upload_url |
| 上行 | vision / ack | revision、status=running/stopped/error、可选 reason |

request_id 与 conversation_id 为 1–128 字节 ASCII 字母/数字/下划线/连字符；reason 最多 256 UTF-8 字节。seq 和 revision 为正整数（uint64）；有效配置禁用时仍保留已发布 revision，未发布/无视觉授权时不得启用视觉。上行消息最大 4096 字节。服务端需先协商能力再解析对应消息；解析只做结构和 session_id 校验，不替代运行时授权、单调序列、请求幂等及 generation 校验。旧 listen/abort 解析器不接受 V2 消息。

设备每 30s 发送 heartbeat，90s 无有效心跳则关闭长连接。conversation/start 必须等待 ACK 后才开始发送 listen/start 与音频；end 仅取消对应语音上下文，不关闭 WS、不停止视觉；abort 仍只取消当前轮。重复 request_id 不得创建第二次会话或结束新会话，旧 conversation_id 不得影响当前会话。视觉配置完整推送、单调 revision、ACK 有界重发与独立 JPEG 通道由 #208 接入；禁用授权即时生效，不等待设备 ACK。

V2 realtime 静默达到原有空闲阈值（且无活跃回复）、ASR 普通故障或回复容量不足时，服务端先取消当前语音上下文、隔离旧输出并停止接收音频，再发送 `conversation/end_requested`。固件校验当前 conversation_id，停止录音/播放、清除待发送与待播放数据，然后发送带新 request_id 的 `conversation/end` 并等待 `ended` ACK；在此之前不得发起新的 start。该通知不代表 WebSocket 关闭，heartbeat 和视觉继续运行。已结束/旧 ID 通知不影响新会话；旧 request ACK 只用于对应请求。若 end 未完成，服务端保持语音禁用，不恢复录音；固件应在 ACK 超时时重连。设备鉴权失败或不可恢复的传输故障仍关闭连接。旧客户端保留原 realtime 断连行为。

OTA 的 websocket 对象中 `session_v2` 为整数 0/1（NVS 键最长 15 字节，不能使用 17 字节的 `device_session_v2`；Hello 能力名不变）（显式 0 可清除旧提示）；服务端仅在语音识别和回复 runtime 均已接入时返回 1。新固件启动时仅将该字段作为探测提示，必须等 hello 回显 `features.device_session_v2=true` 后才进入长连接模式；未回显则回退原按需音频连接。旧固件不声明此能力，仍走原生命周期。`vision_jpeg` 仅在双方支持 V2、设备声明此能力、服务端已接入发布配置读取且存在可派生上传地址的 WebSocket 配置时回显。协商成功不等于授权采集：关闭状态也协商，设备等候 `vision/config` 后才启动；发布开启后无需重连。局域网使用 `ws://192.168.1.125:9322/api/device/ws` 时，板端与服务端都派生 `http://192.168.1.125:9322/api/device/vision/frame`。请将示例 IP 替换为运行 PersonaOS 的电脑的局域网 IPv4 地址。

## JPEG 上传与授权

设备应通过已协商连接收到的 `vision/config` 确认当前授权。服务端每次等候 ACK 3 秒，总共最多发 3 次。设备只接受新版本或相同配置的重发，按相同 session_id 和 revision 回应 `running`、`stopped` 或 `error`。重连后等待新配置。断开、升级或禁用时立即停止取帧和上传，丢弃在途帧，不恢复旧配置。运行中发生致命错误时，同一版本可以从 running 转为 error，迟到的 running 不会清除错误。仅收到配置不能证明画面已送达。

启用后按 `interval_ms` 发送原始 JPEG，默认 1000 毫秒，范围 500–5000 毫秒。`upload_url` 必须与配置的 WebSocket 地址具有相同的主机、端口和路径前缀。WS 在私网或回环 IPv4 字面地址上使用 HTTP，WSS 使用 HTTPS。禁止跟随重定向。标准地址为 `POST /api/device/vision/frame`，保留部署路径前缀。WebSocket、上传、管理员预览和 Agent 必须落在同一服务进程。

| 请求头 | 值 |
| --- | --- |
| Device-Id、Client-Id、Authorization | 与当前握手相同的 MAC、客户端标识和 Bearer 凭据 |
| X-Device-Session-Id | 设备连接的 session_id，不使用 conversation_id |
| X-Vision-Revision | 已发布配置版本，十进制正整数 |
| X-Frame-Sequence | 连接内严格递增的正 uint64，切换配置不重置 |
| Content-Type、Content-Length | `image/jpeg` 和准确字节数，不使用分块传输、压缩或 multipart |

每设备限一帧在途，最长边 640、最短边 480 像素以内，最多 512 KiB。服务端允许网络抖动造成的两帧短时聚集，持续上传速率上限为发布采集频率的两倍。可复用上传连接。204 表示已接收。400 表示格式错误，413 表示字节超限。401、403、409 分别表示认证、授权或会话/版本/序号失效，停止并等待有效授权。429 或 5xx 时退避并丢弃旧帧。禁止积压或补发图片。管理员通过设备实例读取权限访问 `GET /api/device-instances/:id/vision/status` 和 `GET /api/device-instances/:id/vision/frame`。无可用帧时后者返回 404，两者均禁止缓存。

## 设备视觉问答

在配套 xiaozhi-esp32 仓库的 Korvo2 Wi-Fi 视觉构建中使用 ESP-IDF 6.1，执行以下命令生成镜像。默认的 `esp32s3-korvo2-v3` 构建保留 RGB565 拍照，不声明持续视觉能力。

```sh
python scripts/build.py espressif/esp32-s3-korvo-2-v3.0 --name esp32s3-korvo2-v3-vision --language zh-CN
```

视觉版要求设备 Bearer 凭据、可信 WebSocket 地址和已初始化的摄像头。OV3660 使用硬件 JPEG。实测 PID 0x364c 属于 OV3640，硬件 JPEG 取帧超时，该型号改用 VGA RGB565 并在板端编码 JPEG。屏幕 CAM 标识表示后台采集任务已开启，限流退避期间仍会显示。禁用会撤销采集授权，正在执行的驱动或网络调用可能需要等待超时才能释放资源。传感器可能仍向驱动内部缓冲区送帧，关闭采集不代表物理断电。

在设备类型中确认摄像头能力，开启视觉、设置间隔并应用配置。设备需同时协商 V2 与 JPEG，并按收到的配置上传。管理员的设备详情可查看配置同步状态、最近帧和本次连接当前版本的计数。拒绝计数仅统计请求头解析及设备认证通过、可归属当前会话和版本的上传失败。最近错误为 HTTP 状态码。过期时保留最近一次接收的序号、时间、尺寸及字节数，清除图像数据。切换版本后重置展示统计，帧序号仍须在同一连接内递增。

服务端目前仅为下列 Responses 模型名提供内置工具，按名称精确匹配。该列表是部署限制，未逐一完成付费验证。

- `gpt-4.1`、`gpt-4.1-mini`、`gpt-4o`、`gpt-4o-mini`
- `gpt-5`、`gpt-5-mini`、`gpt-5.1`、`gpt-5.2`
- `doubao-seed-2-1-pro-260915`，使用方舟北京站 `https://ark.cn-beijing.volces.com/api/v3`。

设备语音问答使用同一个角色 Agent。模型按需调用 `get_current_view({})`。没有新鲜图片时返回 `unavailable` 或 `stale`，不等待下一帧。每轮最多复制一次 JPEG，重复调用会重新验证设备凭据、连接、已发布版本、开关与原图时效。时效按服务端收图时间加上 3 秒与“两倍间隔加 1 秒”中的较大值计算。关闭后拒绝新读取，已发送给模型的内容无法撤回。仅当前 Agent 执行使用图片，对话历史只保留文本。设备轨迹的 `vision` 事件记录服务类型（OpenAI、火山方舟或其他 Responses 兼容服务）、结果、缓存命中、尺寸、字节数和帧龄，不记录服务地址。只有成功复用本轮帧才计入缓存命中，模型事件提供耗时与可用的 token 统计。

### 验收

- 离线检查可运行 `go test ./internal/boot -run TestCameraResponsesStream`。本地模拟 Responses 服务验证流式调用、原生 JPEG、调用 ID、脱敏，以及模型收到图片后打断时取消请求并阻止迟到文本。
- 付费检查需要显式设置与部署一致的 `PERSONAOS_LLM_MODEL`、`PERSONAOS_LLM_API_KEY`、`PERSONAOS_LLM_BASE_URL` 和可选 `PERSONAOS_LLM_EXTRA_FIELDS`。使用专用测试凭据执行 `PERSONAOS_LIVE_VISION=1 go test -count=1 -v ./internal/boot -run '^TestLiveCameraColors$'`。五次独立问答仅使用合成色块，记录首段文字、总耗时、正确性和可用的 token 统计。
- 方舟验收在 `PERSONAOS_LLM_API_KEY` 中使用已开通该模型调用权限的方舟凭据。设备部署通过「第三方服务配置」里的「Responses API 模型服务」组配置同一模型和 Base URL。
- 2026-12-14 方舟验收运行 49298335882，验收分支提交 `25faeb7`，模型 `doubao-seed-2-1-pro-260915`。五张 256×256 合成色卡全部答对，每轮恰好一次图片读取。首段文字耗时 5.26–8.41 秒，整轮耗时 5.26–8.41 秒，供应商报告每轮 2949–3024 tokens。该运行使用合成色块和角色 Agent，真机取景问答及首音对照待测。
- 真机仍需按 #120、#210 和 #271 分别记录固件、板型、摄像头、网络、开关切换、连续上传、普通对话误调用、视觉正确率、打断和实际首音。模拟服务及合成色块无法验证这些指标。
