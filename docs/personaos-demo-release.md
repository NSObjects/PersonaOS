# PersonaOS Demo 部署与验收

## 启动

本地需要 MySQL 8.4。知识演示另需 Redis 8 Search 与火山方舟 Embedding。Go 版本见 [go.mod](../go.mod)，前端需要 Node.js 22+，本机 API 在处理 WebM/Opus 或腾讯 ASR 时需要 PATH 中的 FFmpeg。Docker API 镜像内置 FFmpeg。

在仓库根目录启动依赖：

```sh
docker compose --profile resources up -d mysql redis
export ECHO_ADMIN_MYSQL_PASSWORD=echo_admin_dev_password
export ECHO_ADMIN_REDIS_ENABLED=true
export ECHO_ADMIN_REDIS_ADDRESS=127.0.0.1:6379
make run
```

在另一个终端启动前端：

```sh
cd web
npm ci
npm run dev
```

访问 `http://127.0.0.1:8000/setup` 初始化空库。升级已有库时使用实际运行配置执行 `make upgrade-access`，容器部署使用 `make docker-upgrade-access`。重新登录核对「第三方服务配置」及 Demo 菜单。API 容器连接同网段 Redis 时使用 `redis:6379`。

部署时用 `npm run build` 构建 `web/dist`，将前端与 API 放在同一 HTTPS 域名。非 API 的前端路由由站点入口接管。将 `/api` 转发到 Go API，保留 Host，允许 live ASR WebSocket 升级，关闭 NDJSON 对话回复和流式上传的代理缓冲。配置 secure cookies，检查 `/api/ready`。麦克风需要 localhost 或 HTTPS 安全上下文。

## 配置第一场演示

1. 使用根管理员登录，在「第三方服务配置」保存 Responses API 模型服务、语音厂商和默认 ASR。用支持 Responses 的非思考模型；按服务文档选择可用的额外请求参数。需要知识库或网页搜索时分别录入方舟和 DeepSeek Search 凭据。检查配置来源和掩码，详细字段见 [配置说明](../configs/README.md#第三方服务)。
2. 在角色资源录入角色名和人格。在知识库资源上传含出处的 UTF-8 资料，例如 [林灯角色资料](examples/character-lore-mist-lighthouse.md)。同一角色可关联多个型号，各型号独立绑定能力。
3. 在音色管理录入已有授权的音色引用。到设备类型保存角色、音色、知识库和要演示的已注册 Tool / Skill，点击「应用配置」，再进入「开始对话测试」。在页面顶部核对已应用版本和运行状态。
4. 在本地和候选发布环境分别记录提交 SHA、浏览器版本、音频设备、区域、服务和音色 ID。仅向协作者共享经过检查的轨迹、试验素材和结果。

## 验收清单

| 场景 | 操作与判定 | 证据 |
| --- | --- | --- |
| 权限与配置 | 根管理员可保存和更新配置，切换角色验证非根会话被拒绝。空白保存保留密钥，显式清除后检查状态变化，恢复正确凭据无需重启。新请求看到新值，执行中的工作继续使用旧快照。 | 浏览器 CI 验证管理操作，候选部署用发布凭据核对实际功能 |
| 角色与配置应用 | 两个型号引用同一角色。修改人格或能力草稿，查看当前快照，重新应用后再发起对话。 | 后台与浏览器 CI |
| 文字与知识 | 普通闲聊、角色事实、典型台词、分集场景、未知事实各问一轮。核对来源、仅人格对照和另一个角色的知识隔离。 | [付费角色知识 CI](https://github.com/NSObjects/PersonaOS/actions/runs/46848324710) |
| 长期记忆 | 在授权测试账号下开启记忆，说出合成偏好；确认积累并写入后新建会话，再问相同事实，演示删除。 | [记忆文档](personaos-demo-memory.md) |
| 工具与技能 | 问一个需要已绑定工具的问题并核对实际执行轨迹，普通闲聊无需工具。带故事请求时查看已应用 Skill 是否实际加载。 | [文字 Demo](personaos-demo-chat.md) |
| 真实语音与合成内容 | 先按键录音，再试自动端点。独立 ASR 回读官方音色的完整文本和流式回复；有已授权克隆音色时重复两条路径。 | [官方音色付费回读](https://github.com/NSObjects/PersonaOS/actions/runs/46837620807) |
| 感知与表现力 | 检查语音轨迹中的 ASR 感知、模型回复与实际 TTS 参数，配对试听快乐、失落和普通场景，并核对错误估计不会使对话偏题。 | [合成样本与轨迹](https://github.com/NSObjects/PersonaOS/actions/runs/46854039708)，听感由评审记录 |
| 浏览器现场 | 正常音量，用实际麦克风与扬声器连续对话 10 次，静听 10 次观察是否误打断，再自然打断 10 次。核对首词保留、旧声音停止、继续播放和禁用、切型、离开时资源释放。测冷、热连接的正式回复与等待提示时间。 | [打断验收 #48](https://github.com/NSObjects/PersonaOS/issues/48) · [时延验收 #116](https://github.com/NSObjects/PersonaOS/issues/116) |
| 轨迹与异常 | 按当前轮次导出 JSON，从 ASR、LLM、Tool、TTS 找到实际执行步骤。有意选择缺少语音配置的型号，核对错误阶段和请求 ID。 | 浏览器 CI 与现场日志 |

发布记录包含通过项、失败项、证据链接与条件。正式发布前核对 [P0 路线图](https://github.com/NSObjects/PersonaOS/issues/122) 的未关闭验收项。目标为从人声结束到可听正式回复低于 1 秒，CI 首包、解码和浏览器输出估计单独记录。合成样本的识别结果不能推广到真人情绪。

## 诊断

- **页面缺失或 403**。先确认当前登录角色和已升级的受管 API 目录，重新登录。语音与对话使用同源 cookie，修改请求还需要 CSRF。
- **火山语音间歇 403**。从执行轨迹记下请求 ID、失败阶段、厂商操作与错误码，用请求 ID 对照服务端日志。检查使用的是豆包语音 Key，已开通所选 ASR Resource ID、TTS Model ID 和音色，排查是否使用不匹配的 2.0 音色或未授权克隆。用同一音色和固定测试句复现，记录时间与厂商 Log ID。链路失败仍计入失败率。
- **模型偶发漏调 Tool**。从设备已应用的快照检查工具绑定和运行时可见性，明确测试问题所需工具，对照轨迹里的可用工具数、工具开始和结束、模型输出。无 Tool 事件表示本次未调用。有 Tool 错误时按工具输出排查凭据、网络和端点，记录首次失败和复测结果。
- **无声音或 ASR 失败**。检查浏览器麦克风权限、录制格式、WebSocket 转发和服务器 FFmpeg。确认到底收到请求失败、空转写或合成音频，再从浏览器轨迹区分收到音频和播放。非双工音色还需在音频控件中确认播放。
