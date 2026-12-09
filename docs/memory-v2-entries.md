# Memory V2: 独立条目存储（阶段 B1）

关联 #222。MySQL 为权威数据；沿用现有 owner_id + character_id、已完成的用户/助手归档、待整理批次和 core 版本屏障。memory_entries 使用数据库分配的 ID，分类 preference/experience/agreement/goal，内容 300 Rune，原始用户消息 ID + 精确引文（最多 200 Rune）、消息时间、创建/更新时间及 revision。每次最多 8 条新增/更新，列表按 ID 游标每页最多 32 条。现阶段不做自动语义去重、容量淘汰、向量索引、单条删除 API 或后台配置。

现有 ClaimPending 在同一事务保存实际认领的用户消息 ID 列表（最多 64），仍按原有逻辑消费队列，失败不重试。新 PublishMemoryEntries 要求当前 claim version，逐条校验引用属于该批次、原始归档属于同一 scope 且 role=user、引文是原文子串，更新必须匹配同 scope 和 entry revision。校验/写入/核心摘要发布同一事务，任意失败全部回滚，成功递增 core version 并清理 claim_sources。旧 PublishCore、legacy 迁移及 ClearMemory 清除 claim_sources；全量 clear 同事务删除 entries，不删除原始归档。原有 core 数据和旧快照无需回放。引文存在不等于事实推导正确，也不能证明内容非敏感；后续模型结果解析、数据最小化和证据验证必须继续执行。条目当前只实现存储和测试，未接入模型整理、Agent recall、管理接口，不会改变实际对话表现。

后续 B2: 既有单次整理输出 core + entries，使用当前批次索引而非模型任意数据库 ID，校验源引文和归纳内容，保护敏感数据，原有 noop/失败/无新增调用策略。C: 有限候选、按需 recall、单条修改/删除时同步核心摘要及版本屏障；Redis 仅在真实召回测试表明需要时添加可重建索引。
