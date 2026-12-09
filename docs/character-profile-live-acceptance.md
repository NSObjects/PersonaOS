# Character Profile V2 真实效果验收

复用现有付费知识库验收环境，不新增每轮模型、Embedding、预检或评审模型调用。

- 在结构化发布 PR #199 合并后，在一次性 CI 数据库中执行 `python3 -u tests/e2e/character_knowledge_live.py --profile-mode compare`。先按现有 `voice_live.py --configure` 流程配置测试服务；不要对生产库运行。
- `legacy` 保持默认；`structured` 只验证新角色；`compare` 在相同模型配置与共享已导入资料下各执行原有 8 个测试场景。对照模式会增加 8 个对话轮次，模型实际调用数还取决于 Tool 循环。通过手动 Demo live voice (paid) 的 web target 选择 character_mode，不自动运行付费测试。
- 输出每轮编译模式、字符数、模型调用数、首模型有效输出等待、HTTP 完整耗时和实际 Usage，以及每模式 P50/P95 和有效样本数。首模型输出可能是工具调用，并不是首文本或首音频；缺失 Usage 不按 0 统计。样本量小，不能视作稳定的生产性能分位数。
- 事实正确、未知事实处理、库隔离及必要检索/闲聊不检索使用已有断言。两个测试角色共享类似行为要求是为了控制变量；后续仍需独立差异化人格、多轮一致性、语音及真机效果人工评审。真实角色授权素材由测试者提供。

通过工程 CI 不代表付费效果验收通过。报告必须注明模型版本、测试模式和实际样本。

## 第二轮真实对照（2026-12-09）

Run [48253878933](https://github.com/NSObjects/PersonaOS/actions/runs/48253878933)，commit `3aae42f`。每模式 8 轮均执行完成，7 项严格通过，未知钥匙编号场景两模式均进入 REVIEW REQUIRED（exit 2）。人工阅读本轮两条回答：明确钥匙编号未知、未将徽章编号归属钥匙；仍复述无关徽章编号，故简洁性不通过。Web voice 全部通过（exit 0）。不将 review 自动改为 pass。

| 指标 | Legacy P50 / P95 | Structured P50 / P95 |
| --- | --- | --- |
| 首模型有效输出 ms | 749 / 1099 | 800 / 1070 |
| 完整请求 ms | 2597 / 2912 | 1876 / 2988 |
| 总 Token | 1613 / 1962 | 1633 / 1991 |
| Prompt Rune | 654 / 660 | 687 / 693 |

样本数每组 8，不能据此断言性能优劣。后续可在手动 workflow 选择 `target=character`、`character_mode=compare`，只运行知识库和角色对照，跳过语音测试与 FFmpeg 下载，仅需 LLM 和 embedding 密钥。原 web 路径和严格退出码保留。此入口不引入新的运行时模型调用，也不重试失败回答。下一步优先使用真实差异化角色验证，未知事实简洁性作为独立质量问题继续跟踪。
