# 真机语音基线（实验室测试，不是生产功能）

目标：同一个 ESP32、同一份 PCM、同一个设备下行实现，先隔离 ASR、Agent、TTS 与设备播放。不要同时调整 AEC、发送提前量或固定等待。

## 1. 自动化基线

```sh
go test -count=1 -v ./internal/modules/device/http -run '^TestFixedPCMThroughDeviceSocket$'
```

真实 SocketHandler、PCM-to-Opus encoder、WebSocket sender；ASR 和 Reply 为测试替身。默认 440Hz、24kHz mono PCM16LE、3.6 秒，预期 60 个 60ms Opus 包。此测试不代表实际扬声器播放成功。

## 2. 真机隔离

只在可信私有 LAN 使用，不开放公网、不使用生产账号、数据库或密钥。测试服务器只编译在测试二进制中，临时 credential 仅绑定指定 MAC（MAC 不是安全凭证，因此不要用于不可信网络）。默认不启动；监听地址必须是明确的私有 IPv4 和端口。

先记录设备原有 OTA 地址与恢复方法。暂时停止原 PersonaOS 实例，若要复用原端口必须确认端口已释放。将下面的地址和 MAC 替换为实际值：

```sh
PERSONAOS_TEST_DEVICE_FIXTURE_ADDR=192.168.1.125:9322 \
PERSONAOS_TEST_DEVICE_FIXTURE_MAC=aa:bb:cc:dd:ee:ff \
go test -count=1 -v -timeout=6m ./internal/modules/device/http -run '^TestPhysicalFixedPCM$'
```

固件访问打印出的 OTA URL，获取临时 WebSocket credential。需要实际执行 OTA 配置获取，不能使用旧 token 直接重连。使用现有配置方式；不需要清空 NVS。若原来使用配对码或其他 OTA URL，测试后应恢复原配置。

唤醒设备进入监听。Auto/Realtime 输入约 16 个音频帧后测试替身产生结果；Manual 需正常停止输入。该探针不识别语音内容，Realtime 也不验证语音打断/AEC。每个测试进程只产生一次固定音频，避免麦克风回声造成无限模拟识别。播放完成后停止测试进程；下一次测试重新启动并重新获取临时 credential。

保存设备串口和服务端日志，确认是否连续听到约 3.6 秒的声音，核对 downlink_packets=60、固件累计 received 增量、state_dropped、queue_rejected、decode_failures、reset 丢弃和队列状态（固件诊断 PR #4）。固件计数含部分本地音效且不是硬件播放 ACK。

## 3. 同一份语音 PCM 对照

可以使用已合法取得的本地语音 WAV，或从独立 TTS 测试取得的原始音频：

```sh
ffmpeg -i reply.wav -ac 1 -ar 24000 -f s16le -y /tmp/reply.pcm
ffplay -f s16le -ar 24000 -ac 1 /tmp/reply.pcm
```

在启动上述测试时额外指定 `PERSONAOS_TEST_DEVICE_FIXTURE_PCM=/tmp/reply.pcm`（最多 30 秒，必须是 24kHz 单声道 PCM16LE，无容器头）。比较本地原始 PCM 与设备播放是否都出现卡顿；设备端走同一生产编码/发送实现。预期包数为 PCM 样本数向上取整到 1440 个样本一帧。

## 4. 恢复

停止测试进程，恢复原服务和原 OTA 配置，再触发设备 OTA 取回原有效凭证。不要将临时 token 写入生产配置。测试不修改原服务数据库或设备注册信息。

本阶段只验证下行；不宣称端到端延迟、打断、ASR、MCP 或 AEC 已通过。基线完成后再修改播放时钟、状态切换或回声策略。

## 5. 误打断和异常回复的日志

同一个 `device_session_id` 内，用 `capture_id` 对齐首次接受的 ASR 候选、首次拒绝的候选，以及最终转写是否启动回复。`reason` 和 `playback_overlap` 记录回声文本判定，`playback_turn` 是比较时对应的播放轮次。`interrupted_turn` 是实际取消的旧轮次，最终转写日志中的 `turn` 可与 `device voice execution` 对齐。重合度基于已提交给 TTS 的文本，无法确定声音的来源。

需要核对原话时，在现有启动命令前加 `PERSONAOS_DEVICE_VOICE_LOG_TEXT=1`。该开关默认关闭。开启后，服务日志会记录 ASR 候选、用于比较的播报文本尾部、最终转写和已交付回复的预览，每个字段最多 160 个 Unicode 字符。用这组日志区分「识别错了」和「识别正确但回复偏题」。日志预览可能包含对话内容，复现结束后移除该环境变量。

## 6. 带相机的本地链路

在明确允许采集的测试场景中，使用 Korvo2 视觉构建、可信私有局域网和专用测试证书。测试证书须包含监听 IP 的 SAN，测试固件须信任其签发 CA。事先备份设备并记录原有连接配置。测试端只按 MAC 提供短期凭据，不得暴露到公网。请勿对生产设备直接运行。

```sh
PERSONAOS_TEST_VISION_ADDR=192.168.1.125:19347 \
PERSONAOS_TEST_DEVICE_FIXTURE_MAC=aa:bb:cc:dd:ee:ff \
PERSONAOS_TEST_VISION_CERT=/private/fixture/server.crt \
PERSONAOS_TEST_VISION_KEY=/private/fixture/server.key \
go test -count=1 -v -timeout=43m ./internal/modules/device/http -run '^TestPhysicalVision$'
```

将测试板 OTA 地址临时指向相同监听地址的 `https://192.168.1.125:19347/api/device/ota`，在 5 分钟内启动。探针使用内存中的发布快照和真实 WSS/HTTPS 处理器，自动执行 10 次开关、检查停用后是否仍收到上传请求、断开连接并等待重新协商，再按 1000 ms 间隔连续开启 30 分钟，最后禁用。服务端记录 ACK、实际解码尺寸、序列和接收数量。另用固件端 `scripts/vision_stats.py` 统计同一时间窗的尝试次数、失败、上传和采集耗时。使用服务端断开不能替代物理断网测试。

语音仍使用一次性固定 PCM，在持续上传期间用 REC 键触发并记录实际播放。记录测试结束后恢复设备连接配置。无外部模型、付费 ASR 或 TTS 请求，测试不输出 JPEG 或录音。真实语音延迟、角色视觉答案和实际动作需分别验收。

## 7. 2026-12-14 真机联调记录（#271）

ESP32-S3-Korvo-2-V3 Vision，固件 2.6.0（`4ff40d1` 工作区构建），PersonaOS 基于 `df998a1` 的工作区构建。设备通过 2.4 GHz WPA2 Wi-Fi 和局域网 WS 连接，板端与服务端 AEC 均关闭，板端音量在联调中从 60 调到 80。Volcengine ASR/TTS，模型 `qwen3.8-flash`，音色未记录。重连后 OTA 返回 200，服务端发现 4 个 MCP 工具。

下面是同一个设备会话 `970734a6-8f8a-4a29-9116-78b34cf6bb65` 的 Auto 样本。服务端耗时以毫秒计。

| 轮次 | ASR 流耗时 | 模型首文本 | TTS 首音频字节¹ | 首次下行 | 下行包数 | PCM 时长 | PCM 最长静音 | 预计播放缺口 | 最长源等待 | 最长写入 | 结果 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| 1 | 2796 | 896 | 2775 | 5608 | 200 | 12000 | 0 | 0 | 2794 | 1 | 正常下行 |
| 2 | 4700 | 809 | 1140 | 5865 | 140 | 8400 | 120 | 0 | 1156 | 0 | 正常下行 |
| 3 | 15123 | — | — | — | 0 | — | — | — | — | — | `no_speech` |
| 4 | 3168 | 1591 | 1909 | 5103 | 184 | 11040 | 60 | 0 | 1920 | 1 | 正常下行 |
| 5 | 8325 | 604 | 853 | 9198 | 201 | 12060 | 60 | 0 | 864 | 9 | 正常下行 |
| 6 | 16503 | — | — | — | 0 | — | — | — | — | — | `no_speech` |

¹ 模型首文本与 TTS 首音频字节取自服务端回复阶段日志。ASR 流耗时包含采集和停顿。四轮实际对话的服务端首次下行范围为 5103–9198 ms，`downlink_starves` 均为 0。串口观察到设备进入 `speaking` 后回到 `listening`。实际首尾、连续性和扬声器首音延迟待现场确认。

同日自动化固定 PCM 测试通过。真机 3.6 秒固定音、Manual/Auto 各至少 10 轮、适用的 Realtime AEC 打断、MCP 动作和表情并行、凭据撤销及重连后的旧轮隔离仍待验收。联调连接使用明文 WS，视觉配置与 JPEG 上行需在 WSS/HTTPS 上验收。

## 8. 2026-12-14 真机视觉与语音并发（#120、#208、#271）

沿用同一块板卡和源码基线，使用嵌入局域网测试 CA 的临时固件，以及单进程 WSS/HTTPS 探针。板卡此前串口识别为 OV3640（PID 0x364c），视觉构建使用 VGA RGB565 取帧后在板端编码 JPEG，目标间隔 1000 ms。10 次启用均收到并解码出 640×480 帧，10 次停用均收到 ACK，停用 ACK 后各观察 1.2 秒，期间没有新上传请求。服务端断开 WSS 后，约 6.35 秒重新连上并同步到当前的禁用配置。物理断网和撤销凭据仍待验证。

持续采集时，用户短按 REC 后确认屏幕显示 `CAM`。串口记录 `idle → connecting → listening → speaking → listening`，播报状态期间的三次 JPEG 上传均返回 204。固定 PCM 的 Auto 轮次为 `8e88591a-321b-40b0-95b7-7dd1260c8119:1`，服务端首包 1048 ms，发送 60 个包，音源时长 3600 ms，预计播放缺口 0 ms，最长包间隔 62 ms。实际听感、首尾完整性及角色显示仍待现场确认。

连续运行 1800 秒后仍有新鲜 VGA 帧。固件记录 1720 次采集，服务端接收 1692 帧（98.37% 的采集、0.940 FPS）。验收要求接收至少 1710 帧，本轮差 18 帧。串口记录 26 次 HTTP 429 和 2 次请求失败（状态 -1）。最终禁用 ACK 用时 201 ms。

| 指标 | P50 | P95 |
| --- | ---: | ---: |
| JPEG 大小（字节） | 14233 | 16165 |
| 单帧总耗时（ms） | 516 | 943 |
| 采集和编码（ms） | 371 | 532 |
| HTTP（ms） | 149 | 558 |

最小内部可用堆 86471 字节，最小可用 PSRAM 2821508 字节，任务栈最小高水位读数 8724。自动恢复遇到串口采集占用。停止采集后重刷并校验原应用和 NVS，设备重新连到原 PersonaOS 服务。

### 同固件复测

2026-12-14 21:49 至 22:19（北京时间），使用原视觉测试镜像复测，只调整服务端上传准入。10 次启停通过，服务端主动断开后 6.30 秒重新连上并同步当前配置。连续上传 1800 秒，设备采集 1754 帧，服务端接收 **1748 帧**（99.66%，0.971 FPS），超过 1710 帧验收门槛。末帧为新鲜 640×480 JPEG，最终停用 ACK 用时 1.202 秒。

串口记录 1748 次 204 和 6 次传输失败（状态 -1），未记录 429。服务端拒绝计数为 5，最近一次为 503。两端的计数来自不同采样位置。

| 指标 | P50 | P95 |
| --- | ---: | ---: |
| JPEG 大小（字节） | 14144 | 14245 |
| 单帧总耗时（ms） | 581 | 858 |
| 采集和编码（ms） | 416 | 501 |
| HTTP（ms） | 173 | 383 |

最小内部可用堆 89239 字节，最小可用 PSRAM 2833756 字节，任务栈最小高水位读数 8720。复测结束后刷回原应用与 NVS，校验通过，设备重新连上原 PersonaOS 服务。

## 9. Device Session V2 空闲回归（#205）

在 `dd23190` 上使用实际认证 WebSocket 路由。客户端 121 秒内只发送心跳，在原 session 收到 5 次 ACK。之后新建语音会话，检测到 STT、TTS start、2 个 Opus 包和 TTS stop。测试使用固定识别和回复数据。

```sh
PERSONAOS_TEST_DEVICE_IDLE=1 go test -race ./internal/modules/device/http -run '^TestDeviceSessionIdleBeyondLegacyTimeout$' -count=1 -timeout=3m -v
```

`TestDeviceSessionHeartbeatTimeoutAllowsReconnect` 使用同一认证路由，等待最后一次心跳后的服务端超时。测试确认旧连接和连接槽已释放，再用同一设备凭据建立新 session 并完成一轮固定识别和回复。

```sh
PERSONAOS_TEST_DEVICE_IDLE=1 go test -race ./internal/modules/device/http -run '^TestDeviceSessionHeartbeatTimeoutAllowsReconnect$' -count=1 -timeout=2m -v
```

## 10. 视觉开启与关闭的首音对照（#120）

同一块设备使用相同固件、角色、模型、音色、网络、监听模式和固定问句。视觉开启组须确认摄像头持续上传。用同一声学时间轴标记说话结束和扬声器正式回复首音。每个条件记录至少 20 轮有效首音，失败轮也写入 CSV。

```csv
trial,environment,connection,scenario,vision,result,speech_end_ms,reply_onset_ms
```

每行使用唯一的 `trial`，同一对照组使用相同的环境、连接条件和场景，`vision` 填 `off` 或 `on`。服务端首包可在验收记录中另附。

```sh
python3 tests/e2e/voice_latency_report.py /path/to/trials.csv --compare-vision
```

报告包含各组失败率、有效首音样本数、P50、P95 和开启视觉后的 P95 增量。任一组不足 20 个有效样本或 P95 增量超过 200 ms 时，脚本返回退出码 2。

## 11. 视觉问答现场验收（#210）

视觉开启且确认设备正在上传时，用同一角色测试至少 10 道当前画面题和 10 道普通语音题。画面题覆盖手持物体、颜色、数量及改变摆放后的画面变化。现场按实际场景判断回答，将每轮标为 `correct`、`incorrect` 或 `failed`。每轮结束后从设备执行轨迹导出诊断 JSON，避免早期轮次被滚动淘汰。记录说话结束和正式回复首音在同一声学时间轴上的位置。

```csv
trial,kind,result,trace,speech_end_ms,reply_onset_ms
```

每个完成的普通语音轮次都须在 `prompt` 结束事件中有 `vision_tool_enabled=true`，证明这一轮已向角色提供取图工具。视觉关闭或缺少该标记的旧轨迹会计为证据不足，需要重新采样。上传状态仍需现场确认。

`kind` 使用 `visual` 或 `ordinary`，`trace` 填相对于 CSV 的设备诊断 JSON 文件名。保留失败行。失败轮可省略声学时间，缺少轨迹时报告标记为证据不足。首段回复文字延迟从服务端开始生成语音回复算起，到第一段非空回复文字为止。正式回复首音依据现场声学标注。轮次总时长来自设备轨迹。

```sh
python3 tests/e2e/device_vision_report.py /path/to/vision-trials.csv
```

正确的画面回答须同时有成功的取图事件。画面组须达到 80%，普通语音组至少要有 10 次完成且所有普通语音轮的视觉调用次数为零。缺少证据或未通过时退出码为 2。报告汇总首段回复文字延迟、可听首音和轮次时长的样本数与 P50/P95。
