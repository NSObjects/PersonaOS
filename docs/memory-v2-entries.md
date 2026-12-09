# Memory V2: 独立条目存储（阶段 B1）

关联 #222。MySQL 为权威数据；沿用现有 owner_id + character_id、已完成的用户/助手归档、待整理批次和 core 版本屏障。memory_entries 使用数据库分配的 ID，分类 preference/experience/agreement/goal，内容 300 Rune，原始用户消息 ID + 精确引文（最多 200 Rune）、消息时间、创建/更新时间及 revision。每次最多 8 条新增/更新，列表按 ID 游标每页最多 32 条。现阶段不做自动语义去重、容量淘汰、向量索引、单条删除 API 或后台配置。

现有 ClaimPending 在同一事务保存实际认领的用户消息 ID 列表（最多 64），仍按原有逻辑消费队列，失败不重试。新 PublishMemoryEntries 要求当前 claim version，逐条校验引用属于该批次、原始归档属于同一 scope 且 role=user、引文是原文子串，更新必须匹配同 scope 和 entry revision。校验/写入/核心摘要发布同一事务，任意失败全部回滚，成功递增 core version 并清理 claim_sources。旧 PublishCore、legacy 迁移及 ClearMemory 清除 claim_sources；全量 clear 同事务删除 entries，不删除原始归档。原有 core 数据和旧快照无需回放。引文存在不等于事实推导正确，也不能证明内容非敏感；后续模型结果解析、数据最小化和证据验证必须继续执行。条目当前只实现存储和测试，未接入模型整理、Agent recall、管理接口，不会改变实际对话表现。

后续 B2: 既有单次整理输出 core + entries，使用当前批次索引而非模型任意数据库 ID，校验源引文和归纳内容，保护敏感数据，原有 noop/失败/无新增调用策略。C: 有限候选、按需 recall、单条修改/删除时同步核心摘要及版本屏障；Redis 仅在真实召回测试表明需要时添加可重建索引。

## 阶段 B2：整理器集成

生产环境共享 CachedMemoryStore 已实现条目候选读取与原子发布接口。每次既有整理任务认领后，只读最近更新的最多 8 个条目（最多 2400 Rune 内容，另有 JSON 元数据），作为本次修正候选；不把独立条目全部拼进在线对话。候选库读取失败结束当次已认领整理，不降级重复请求或重试。兼容只实现旧摘要接口的内部测试/调用者。

同一个既有模型请求输出原 core 的 action/stable/dynamic，并可附 entries。来源以本批次 1-based source_index 指定；target_index=0 新增，1..N 更新本次候选；模型不提供数据库主键或 revision。服务端转换为真实 ID、版本和原文引文，在输入可见的用户文本中先验证精确引文，再由 MySQL 验证原始归档及认领批次。内容和引文复用现有数字/邮箱限制与隐私提示，形状/类型/长度必须合法；这是有限的规则，不是完整敏感信息识别或语义验证。候选及当前结果范围内抑制同类型相同内容新增；修正只能基于当前候选和新依据，不提供全库语义去重。noop 禁止携带 entries；合法无变化不写摘要。任意非法条目导致本次发布失败，原摘要和条目保留，已认领批次不重试。原阈值、空闲判断、失败策略、模型数量不变；增加的仅是符合整理条件的后台候选 DB 读取和有界输入输出。Recall Tool、后台条目管理和真实付费效果验收仍未实现。

## 阶段 C1：按需召回 Tool

后台创建 builtin Tool，reference=recall_memory，绑定设备类型并应用。只有运行时存在记忆检索器、当前轮 opt-in、服务端已认证 owner/character 且持有有效 turn lease 时才暴露。Tool 参数仅 query（1–4 个空白分隔的字面关键词，各最多 32 Rune），模型不能选择 scope、ID、结果数或查询字段。普通闲聊无需调用，已在核心摘要/当前对话中明确的信息无需查询。角色故事/设定的事实仍由设备绑定的知识库负责，用户自己的经历、偏好、约定和目标才由 recall_memory 查询。

MySQL 通过参数绑定 LOCATE 对 content 查询任一词命中，按 updated_at DESC/id DESC 返回最多 5 条，附分类、内容、原用户消息时间，不返回原文引文、数据库 ID、身份或归档。字面搜索不理解同义词，且可能扫描当前作用域全部条目；没有向量或语义排序，也不承诺大规模检索性能。查询 250ms 超时；每轮最多执行一次，不重试、不缓存 Tool 结果，避免清除后的旧结果复用。查询前后检查本地 scope lease/clear reservation；已传入模型的内容无法撤回，多进程清除仍未提供分布式屏障。未找到或失败均应明确不记得，不编造。结果沿用既有 Eino 工具链及执行轨迹（轨迹可能包含返回的记忆摘要），不增加普通对话 DB 查询/额外模型请求，但已配置设备会额外携带 Tool schema；主动召回需要正常 Tool 循环的后续模型请求。C2 条目管理/删除与真实付费多会话测试待完成。

## 阶段 C2a：独立条目查看

GET /api/demo/memory/:id/entries?after_id=0（固定每页 16 条，读取 17 条判定后续页）；新增受管路由，既有角色需授予路由权限。owner 从认证上下文、character 从已发布设备配置取得，拒绝无效游标，查询始终按 scope 和 ID。只返回条目管理所需字段（ID/revision/cursor 使用十进制字符串以保留 JS 64-bit 精度），含来源时间和原文引文，不返回 owner、character 或原始消息主键。Web 现有长期记忆弹窗内独立分页；读取失败不妨碍原有全量清除；清除或刷新会卸载旧页面、取消请求及重置游标。无对话路径 IO、模型调用或数据库迁移。

C2b 单条修改/删除不能只删 entry：当前 core 是非结构化摘要，可能保留同一事实或其改写，旧 pending/in-flight 整理也可能复活事实；不能把清除其他无关 core 内容隐含在单条删除操作中。下一阶段需明确摘要来源和失效/重建契约，并处理待整理队列、旧会话上下文、版本屏障和多实例边界；在此之前仅提供查看和既有全量清除，不宣称单条遗忘完成。

## 阶段 C2b1：复核式单条删除（显式管理操作）

当前 core 的 Stable/Dynamic 为自由文本，无法可靠反向映射到单个 entry。没有证明来源完整性之前，不自动做字符串删除或模型重写、不隐式清空无关摘要。本阶段提供用户明确复核后的事务删除，而非自动精确遗忘。后续若需要自动删除，可演进为 entry ID/revision 引用的可重建 core 投影；旧自由文本须显式迁移或人工复核，不回放历史归档。

GET /api/demo/memory/:id 返回权威 core 内容和 core_version（十进制字符串；仅支持版本化存储时返回），不是交互热路径缓存。POST /api/demo/memory/:id/entries/:entry_id/delete，JSON 包含 entry_revision、core_version（十进制字符串），明确提供复核后的 stable 和 dynamic（可为空，不可缺失），reviewed=true、discard_pending=true。服务端认证 owner、解析已发布 character，校验长度、旧隐私规则及版本。操作前本地 reservation 拒绝排队写入，成功后使旧 turn lease 和缓存失效。MySQL 锁定 core scope，校验 core version 与目标 entry revision，删除目标条目、替换明确复核后的 core、递增 core version、清除 claim_sources 及该 scope 现有待整理队列（明确授权，避免旧批次复活），同一事务提交。未选中的 entries 不删除。旧 claimed 发布因版本冲突失败；失败/冲突不更改任何记忆。已发送给模型的内容、现有短期会话、原始归档不删除；新对话可以形成新记忆；人工复核仍可能遗漏语义相同的事实或其他重复条目。单进程本地屏障，不承诺跨进程实时缓存一致性。此 PR 先提供后端契约和测试，UI 复核流程另行接入后才对普通用户展示删除操作。
