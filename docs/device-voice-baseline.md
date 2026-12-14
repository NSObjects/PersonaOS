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
