# PersonaOS Voice Demo — Opus

The browser demo uses the existing `github.com/NSObjects/go-speech` SDK; PersonaOS does not implement vendor ASR/TTS protocols or add a voice orchestration framework.

## Push-to-talk path

1. `/agent-demo` records **native Opus** with `MediaRecorder`: Ogg Opus when supported, otherwise WebM/Opus. Browsers without either encoding report an unsupported format instead of pretending PCM is Opus.
2. `POST /api/demo/asr` accepts `audio/ogg;codecs=opus` or `audio/webm;codecs=opus` (maximum 1 MiB). It validates an Ogg Opus stream and its duration. For WebM/Opus, FFmpeg **remuxes without re-encoding** into Ogg Opus.
3. Aliyun and Volcengine ASR receive consecutive complete Ogg Opus pages through `go-speech`. Aliyun uses the nominal input sample rate from `OpusHead` (48 kHz when unspecified), while Volcengine retains its 16 kHz request; Tencent ASR does not accept the SDK's Ogg Opus format, so FFmpeg decodes the captured audio to PCM16LE, 16 kHz, mono.
4. Eino Agent uses the applied character persona, with optional memory.
5. `POST /api/demo/tts` synthesizes using the Voice resource in the **applied device-type configuration**. It uses **Ogg Opus** for Aliyun (24 kHz) and Volcengine (48 kHz). Tencent uses MP3 because its current SDK provider does not support Ogg Opus.
6. The browser requests Opus when `audio.canPlayType('audio/ogg; codecs="opus"')` reports support, and requests MP3 otherwise. The HTTP response carries the actual `Content-Type` (`audio/ogg` or `audio/mpeg`).

The client does not send a provider, secret, or Voice ID. Provider selection and voice reference are server-controlled.

## Deployment and provider configuration

**FFmpeg must be available on the PersonaOS server PATH** to remux WebM or decode for Tencent. The Docker runtime image includes FFmpeg. Direct Ogg Opus sent to Aliyun or Volcengine does not require FFmpeg. For local runs on macOS, `brew install ffmpeg` if using browsers that record WebM.

Configure the Responses API model and speech credentials in **第三方服务配置** using a root login session. Select ASR separately under **语音识别**. For a service group with no saved row, the API reads these server-only environment values:

| Provider | ASR settings | TTS settings |
|---|---|---|
| Volcengine | `VOLCENGINE_API_KEY`, optional `VOLCENGINE_ASR_RESOURCE_ID` | `VOLCENGINE_API_KEY`, optional `VOLCENGINE_TTS_MODEL_ID` |
| Aliyun | `DASHSCOPE_API_KEY`, optional `DASHSCOPE_WS_ENDPOINT` (SDK default when unset) | Same credentials and optional endpoint |
| Tencent | `TENCENT_APP_ID`, `TENCENT_SECRET_ID`, `TENCENT_SECRET_KEY` | Same credentials with a valid numeric voice ID |

In the capability resources admin interface, create a Voice resource using the provider key and exact vendor voice ID as the reference. Associate it with any dynamically created device type, then **应用配置**.

## Live Ogg Opus upload

For an Opus-capable ASR provider, the same authenticated `POST /api/demo/asr` accepts a continuous `audio/ogg;codecs=opus` request without a Content-Length (HTTP/1.1 chunked, or an HTTP/2 streaming body). It opens ASR on the first complete OpusHead and forwards each complete Ogg page immediately. It does not buffer the full recording or add replay pacing. The response is the final transcript when the input ends. Fixed-length upload remains available for providers that require PCM. Configure any reverse proxy not to buffer the streaming request.

The real CI sends a synthetic fixture in short Ogg pages paced at the client and reports capture-inclusive ASR time separately from upload-end to transcript time. The browser opens `GET /api/demo/asr/live?format=ogg|webm` during recording setup. Capture starts locally while the WebSocket connects, and already captured chunks are sent in order once ready. The same-origin authenticated WebSocket returns `ready`, accepts binary audio chunks and the text `end`, then returns the final transcript as `done`. For WebM Opus, FFmpeg remuxes incrementally without re-encoding; Ogg is forwarded directly. A provider requiring PCM returns `batch`, so the browser sends the complete recording in a fixed-length upload. Reverse proxies must support WebSocket upgrades and preserve the original Host.

## Streaming voice reply API

`POST /api/demo/chat` accepts the usual chat payload with `Accept: application/x-ndjson`. Eino starts concurrently with the TTS handshake and emits assistant text increments into one duplex TTS session while audio is received concurrently. The response contains newline-delimited JSON events:

- `{"type":"audio","mime":"audio/ogg","audio":"<base64 chunk>"}`: consecutive bytes of one audio stream, not independent playable files.
- `{"type":"done","reply":{...}}`: the ChatOutput fields, emitted after successful audio completion.
- `{"type":"error"}`: terminal failure after the response has started. Errors before the first chunk retain normal HTTP error handling.

A client must receive the done event before treating the turn as complete. The existing JSON chat response is for text-only chat. The browser uses the streaming reply endpoint for Aliyun and Volcengine voices. It parses Ogg pages across HTTP chunks and decodes Opus packets with WebCodecs, scheduling audio through Web Audio without waiting for the complete response. The browser must support WebCodecs audio decoding. The existing Tencent MP3 playback remains unchanged.

## Scope and acceptance

- Opus-capable providers use live browser upload and streaming reply playback. The browser supports manual controls, Silero auto endpointing and opt-in hands-free interruption.
- Opus improves transport efficiency; it does not by itself make the Demo real-time. TTS SDK chunks are concatenated into a playable Ogg Opus stream.
- The server bounds input payload size, decoded length and output size, and preserves authentication, CSRF and `device_type:read` RBAC.
- Do not use real children's personal voice recordings during an unconsented Demo.
- Offline CI validates format selection, boundaries and SDK mocks. **Live cloud ASR/TTS requires paid credentials and must be smoke-tested separately**.

## Live acceptance (Aliyun)

The separate [Demo live voice workflow](../.github/workflows/demo-live-voice.yml) runs automatically on relevant pushes and can also be dispatched manually. It uses an ephemeral MySQL instance, a synthetic Mandarin test sentence, and the actual authenticated Demo APIs. It verifies Ogg Opus TTS output using FFmpeg, ASR recognition, the Eino reply, synthesized reply audio, and preference persistence and recall in a new session without chat history. The job summary records ASR request duration, first received reply audio bytes and total streamed reply duration, plus server timings for the TTS handshake, first LLM text, first sent TTS text and first received audio bytes. These are transport diagnostics, not first audible speech. The deployment latency target is under 1 second from end of user speech to first audible reply, including endpointing, provider calls and device playback; measure it on the actual deployment network and device, not a remote CI runner. This is a paid API test, not a physical microphone or browser autoplay test.

Repository configuration:

- Secrets: `DASHSCOPE_API_KEY`, `PERSONAOS_EMBEDDING_API_KEY`, and `PERSONAOS_TOOL_EVAL_DEEPSEEK_API_KEY` or `DEEPSEEK_API_KEY` for the pinned Responses model in this workflow.
- Variables: optional `DASHSCOPE_TTS_VOICE` (defaults to `longanyang`) and `DASHSCOPE_WS_ENDPOINT` (only for a non-default endpoint).

Missing credentials fail the live job explicitly; the regular CI remains independent. Use a fast non-reasoning model for this voice Demo.

## 实时执行轨迹

角色对话页的「执行轨迹」视图与对话共用本轮 NDJSON 流；记录表、时间概览和检查器由事件实时投影。通过 `POST /api/demo/chat?trajectory=1&voice=0`（`voice=1` 为双工语音回复）与 `Accept: application/x-ndjson` 获取 `trace`、`reply_preview`（累积文字预览）、`audio`（语音模式）、`done` 或 `error` 帧。每条执行记录以本轮 invocation ID 配对 start/end，时间单位为 Unix 毫秒。缺失的耗时及 Token 不估算。队列饱和时通过 `trace_gap` 标明观测不完整。工具参数和输出仅保留有界文本，不采集模型系统提示词、供应商凭证或原始音频到轨迹记录；轨迹在单进程 Session 中有界保留，可独立订阅，无持久化。模型输入目前展示消息及工具数量。

### 执行耗时

- 流式模型与双工 TTS 的首输出通过同一 invocation 的 `first_output` 事件记录，首输出等待为该调用开始至第一段有效输出的实测时间，不是供应商报告的精确首 Token 时间。非流式模型没有此指标。
- Memory 记录实际偏好读取的成功或失败及事实数量；RAG 记录实际 Redis 检索及命中数；Skill 记录实际加载及名称。未触发的阶段不产生记录，后台记忆提取不算作本轮同步执行。
- ASR 结束等待和非双工 TTS 使用浏览器单调时钟实测完整等待时间，包括客户端和网络开销，不加入服务端时间轴，不代表云厂商的纯处理耗时。

### ASR 感知与 TTS 演绎验收

火山 ASR 支持时，最终 ASR 响应可附带情绪、语速和音量估计。浏览器在本轮「ASR 结束等待」轨迹中记录转写及感知值，并随本轮对话发送。厂商返回空值时，对话照常进行。语音感知只进入当前模型请求，长期记忆只接收对话文字。

[火山 ASR 付费验收](../.github/workflows/volcengine-asr-live.yml) 使用开心、失落、普通闲聊三段合成样本。每段样本先用火山 ASR 转写，再把同一段转写分别交给同一角色，有感知和无感知各生成一次回复；普通闲聊还会额外注入一个故意不匹配的情绪估计。工作流记录实际 ASR 感知、模型回复、TTS 音色和格式、实际提交文本及模型调用次数，并保留输入音频和回复音频。情绪标签以 ASR 实际返回为准，样本的预设演绎用于区分输入条件。

人工回听时逐对核对语境、角色风格和情绪估计错误时的措辞。三段合成语音只用于验证链路和对照效果。真实用户的情绪识别准确率需要单独的标注样本和评估。

### Seed-TTS 3.0 音色管理

在独立的「音色管理」页面通过「新增音色」录入官方音色或已有授权音色 ID，选择火山引擎时使用 3.0 音色 ID。阿里云、腾讯云仍可正常创建。在独立的「声音复刻」页面创建克隆音色，上传经授权的录音，查询训练状态并试听厂商返回的音频。确认启用后保存厂商返回的 Speaker ID；此时可以像官方音色一样绑定设备类型、发布配置和正式合成。首次正式合成可能产生音色槽位费。新克隆音色默认禁用，训练试听不调用 TTS。复刻启用后直接使用同一条音色资料，无需再次录入。设备类型通过 voice_id 引用音色资源；发布时使用已确认配置快照。

`VOLCENGINE_API_KEY` 和可选的 `VOLCENGINE_TTS_MODEL_ID` 用于两种音色的 Seed-TTS 3.0 合成。旧 2.0 音色需要更换为 3.0 音色。复刻当前支持后付费自定义 ID 和中文参考录音，不持久化原始录音。已有数据库执行 `make upgrade-access` 后重新登录。

实时双工语音回复自动根据已生效音色的厂商和 SDK 的 `TextInlineTag` 能力启用 Seed 语音演绎，无需额外开关。未支持该格式的客户端继续使用普通文本合成。LLM 按角色表达选择必要的统一语义控制（如 `@{voice:happy}`、`@{sound:laughs}`），单条 Assistant 消息通过统一 Control Decoder 解析，能力快照同时约束 Prompt 和执行。Seed 语音编码器消费事件并转换为原生 Audio Tag；对话正文、网页预览与记忆不包含已解析控制标记。自然表达不强制添加标签。执行轨迹记录 `Expressive`、`Text format` 及实际提交的文本。SDK 接受标签不代表所有音色都能产生相同的听感，需实际试听。

官方文档：https://docs.volcengine.com/docs/doubao-voice/seed-tts-3-0-voice-cloning-register?lang=zh

[Seed 付费验收工作流](../.github/workflows/seed-expressive-demo.yml) 将 Seed-TTS 3.0 实际生成的 Ogg Opus 音频交给独立的阿里云 ASR 回读，覆盖完整文本合成和带演绎控制的双工对话。双工使用固定模型分片，确保各音色收到相同的内容。回读比较允许标点、空格和同一时间的写法差异，逐字检查先后顺序。工作流摘要记录每个音色及合成路径的转写，试听产物包含对应音频。

通过仓库变量 `VOLCENGINE_TTS_VOICE` 指定已授权的官方音色，并配置 `VOLCENGINE_API_KEY` 和 `DASHSCOPE_API_KEY`。如需同时验收已训练且已授权的克隆音色，通过仓库变量 `VOLCENGINE_TTS_CLONE_VOICE` 指定与官方音色不同的 ID。缺少克隆音色 ID 时，工作流会单独记录该音色为 `NOT VALIDATED`。

### 浏览器自动结束录音

对话页默认启用静音自动发送。检测到持续有效声音后，连续静音约 700 ms 自动结束本轮录音；仍可手动结束，最长录音 14.5 秒。Silero V5 通过 Web Audio AudioWorklet 从同一麦克风检测端点。模型、WASM 和工作线程脚本由前端构建提供。浏览器不支持时仍可手动结束。

### 按键与持续监听打断

回复生成或播放时按「打断并录音」，立即取消浏览器播放和旧请求；服务端等待原会话轮次释放后允许继续录音。也可以选择「停止回复」。已完成轮次保留在会话历史，未完成轮次不加入会话历史。新增受管 API 后，已有数据库需执行 `make upgrade-access`。启用「持续语音对话」后，同一个开启回声消除与降噪的麦克风用于 Silero 和 Opus 录音。检测到新话音后立即停止本地旧回复，录制新话音，并等待服务端释放旧轮次后才提交新对话。延迟音频路径固定为 300 ms。实体扬声器的回声、首词保留与实际可听时间以 [现场验收](personaos-demo-release.md) 为准。

### 语音感知 A/B 对照记录

[付费样本、实际感知值、提交文本与试听文件](https://github.com/NSObjects/PersonaOS/actions/runs/46854039708)来自同一官方音色和合成输入。每对使用同一转写，分别省略和传入感知值。以下结论来自对照回复正文和实际提交的 TTS 文本。

| 样本 | 实际 ASR 情绪 | 未传入感知 | 传入感知 |
| --- | --- | --- | --- |
| 赢了比赛 | `happy` | 庆祝后建议记下顺利的做法，提交笑声和愉快标签 | 简短道贺并询问如何犒劳自己，提交愉快和轻笑标签 |
| 比赛没通过 | `neutral` | 先休息，并建议之后一起分析，提交叹气标签 | 先停下并喝水，提交疲惫标签 |
| 聊窗边的花 | `neutral` | 询问想聊什么，提交愉快标签 | 延续养花话题并给出光照、浇水两个方向，提交深吸气标签 |
| 聊花并注入错误估计 | 手工输入 `sad` | 以同一无感知回复为对照 | 继续询问养花，没有根据错误估计判断用户的情绪。未提交情绪标签 |

两组回复都能根据文本接住语境。样本中失落输入被识别为中性，也没有显示传入感知后能稳定改善回复选词或表达。每个回复用一次模型请求。音频文件均通过解码检查，实际听感仍需用同组录音盲听，分别记录是否自然、语气是否合适、有没有读出标签。上述合成样本不能用来估计真人情绪识别准确率。
