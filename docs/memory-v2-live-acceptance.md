# Memory V2 真实模型验收

手动运行 Demo live voice (paid) workflow，target=memory。使用现有 deepseek-flash（非思考）Responses 基线、一次性 MySQL、管理 API、真实 Agent 与后台 scheduler。不注入 SQL 记忆、不强制整理、不修改生产阈值、不自动重试模型。共享 provider 配置仍要求已有 embedding key，但 memory target 跳过付费 embedding probe、语音和知识库测试。两次真实用户消息达到 3000 字符阈值，每次启用记忆的请求按 UUID 只读查询 CI MySQL，最多等 60 秒确认用户和助手消息均已归档。整理结果通过管理 API 轮询最多 90 秒；全部使用新 UUID，不传 history。测试脚本显式区分自然召回和指定 recall_memory 的工程验收，记录模型次数、token、首输出与工具结果，不把显式调用当作自然选择准确率。

覆盖：提取两个独立条目，普通对话无额外检索且一次模型调用，新会话自然回答，显式 Tool 返回证据，记忆 opt-out、不同角色隔离，真实更正同一 ID 的 revision，人工明确保留摘要的删除、删除后 Tool 无命中且不编造、保留其他偏好、全量清除。测试数据和人工复核内容均为固定虚构测试事实；真实用户的人工复核不能由此脚本替代。失败不放宽断言或自动重跑。尚未执行付费验收；不证明所有自然语言、所有角色、不同用户或分布式删除正确性。
