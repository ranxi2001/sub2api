# 409 省略加密内容（Beta）

入口：系统设置 → 网关设置 → 网关转发行为 → **409 省略加密内容（Beta）**。
默认关闭。管理员保存后，对后续触发条件匹配的请求生效，无需重启。

HTTP `/v1/responses` 支持 JSON/SSE 有损续接。WebSocket 的 `http_bridge`、`ctx_pool`、`shared`、`dedicated`、`passthrough` 路径可在确认当前轮尚未发送、原账号失去资格时，保持原客户端连接和 session 标识，按正常准入重新选择合格账号。重选受现有账号切换预算限制，无需点击确认、重开会话或重新输入。

这是有损恢复。只要现存最新用户请求、原始指令或可信同任务摘要足够，旧不可读 agent 历史可以省略；不要求恢复完整历史。可读消息、已完成工具的调用参数、结果、ID 和顺序保留。旧 agent/reasoning 内容转换为有明确出处的普通上下文，密文用不可用标记替代。`previous_response_id`、`conversation` 及旧账号会话绑定在重建时一起解除，建立新的上游会话。不能保证缺失历史后的结论完整或供应商接受。

HTTP 当前轮尚未发送时，原账号的本地 `owner_rate_limited`（429）和 `owner_overloaded`（503）也进入上述续接流程，无需等待原账号恢复。重新选择的账号仍须通过正常准入；原账号的限流和过载截止时间保持不变。开关关闭时仍返回原错误及 `Retry-After`。实际发到上游后收到的 429/503 不属于这个恢复入口。

以下条件继续返回原错误：

- 最新请求完全不透明且无可读任务线索，也无匹配的未来 shadow 记录。
- 只有服务端指针而没有可读当前意图；当前轮工具调用/结果不成对或状态未确认。
- 交付未确认、owner 冲突、共享存储错误。
- 压缩端点、当前生成已发送或发送结果不明；已经输出的生成和已完成工具不自动重放。前一轮成功完成不阻止新的未发送轮次恢复。

本功能不针对任意供应商 409 进行删改重试。省略后的实际发送仍检查用户、Key、分组、模型、余额、额度、账号状态和并发；没有可用账号仍会失败。上游拒绝或交付不确定时不自动重新发送。既有 owner 缓存不清空、不改归属；新输出仍通过现有交付屏障登记。

管理 API 字段：`openai_409_omit_encrypted_history_enabled`，沿用管理员系统设置 GET/PUT。旧客户端不发送该字段时保留已保存值。普通用户不能逐请求启用。读取失败按关闭处理；日志仅记录省略与上下文损失，不记录密文、正文或摘要。

启用后可为未来请求保存已成功交付、工具关系完整的可读上下文。共享 shadow 按用户/API Key、分组、模型、客户端会话及精确 opaque 任务标识隔离，最长 30 分钟，每个用户/API Key 最多八条、合计 512 KiB。当前首个恢复形态是一个精确 opaque agent 项且没有新意图或未配对工具；已有可读意图优先。原始 owner 不改归属，独立 epoch/CAS 和最终发送前的记录复读防止复用、延迟发布及失效关联。恢复文本仍接受审核，带不保留正文的来源标记。不存在的历史不能回填成 shadow。

关闭后，后续请求恢复严格行为。无需数据库迁移或清 Redis；回退旧二进制会忽略此设置。切换不会取消在途请求，已省略的信息无法由关闭开关恢复。

回归用虚构历史、隔离 Redis 和 localhost 上游验证，不代表真实供应商兼容或生产验收。参考 #812 中的 BPS 历史省略机制，本功能在项目自己的原生 Responses 路径实现，没有加载第三方插件或复制未知二进制代码。

## HTTP 工具搜索续接（#1376）

首轮 HTTP Responses 可能返回 `tool_search_call`，但尚未产生加密 agent 消息。开启 409 Beta 后，网关可以为完整交付的搜索保存一条仅限 HTTP 的来源证明。它沿用用户、Key、分组、会话、模型和调用 ID 的隔离，另核对调用指纹及搜索前的用户消息摘要。后续追加的用户消息不影响旧搜索的校验。证明不保存用户正文、搜索参数或工具目录原文。

此路径仅适用于有可读用户消息、没有服务端会话指针、没有已知归属或交付冲突的 HTTP 历史。重建时仍须提供完整调用和对应结果。第一次恢复使用该目录时在发送前原子绑定目录摘要，成功交付后确认。后续恢复会核对目录是否变化。普通函数、自定义工具和 WebSocket 不能借该证明获得执行或续接权限。已有加密任务的归属和交付检查照常执行。

Redis 中每个用户与 Key 组合仍共用 128 条工具记录，最多 32 条已确认的工具搜索记录享有淘汰优先保护。有效期仍最多 30 分钟，优先保护不续期。已有的缺失、失败、过期或冲突记录不会因升级而补发证明。旧版无法使用新版的无归属搜索证明，回滚后相关恢复可能再次被拒绝。

出现工具来源无法验证的提示时，HTTP 状态和错误码仍为 `409` 和 `encrypted_agent_recovery_owner_conflict`。保留原对话和已有结果，持续失败时可用文字概述进度并另开对话。先核对已执行操作，避免重复执行。

## 同一用户跨 Key、跨分组续聊（#1402）

在「系统设置 → 网关设置 → 网关转发行为」先开启「409 省略加密内容」，再开启「同一用户跨 Key、跨分组续聊」。新开关默认关闭，管理员设置字段为 `openai_same_user_continuation_enabled`。保存后对后续请求生效。旧客户端省略该字段会保留原值。两项都开启时才会建立和使用跨范围索引。旧版兼容模式优先，关闭任一开关后停止跨范围恢复，已有记录按原期限过期。

例如，用户在分组 A 收到一次工具搜索，换到分组 B 的另一把 Key 后带上原任务、搜索调用和结果继续请求。若当前轮需要省略未知归属的加密历史，网关先在当前 Key 和分组内验证。只有当前范围查无记录，才根据短期索引核对原始交付。通过后沿用现有 409 恢复流程，发送可读上下文及已完成的结果。新请求使用 B 的账号、权限、并发、额度和计费规则。分组 B 无可用账号或模型权限时仍然失败。

- 仅支持原生 HTTP Responses（JSON 和 SSE）。要求同一认证用户、同一团队范围（个人与团队隔离）、相同的显式会话或线程标识、会话哈希、请求模型和转发模型。仅有内容推导的会话或 `prompt_cache_key` 不够。服务端指针、WebSocket、压缩、可读上下文缓存和旧账号绑定不跨范围共享。
- 要求客户端带回相同的搜索前用户消息、搜索调用和完整配对结果。若原证明绑定加密任务项，也须带回对应原项并通过原归属和交付版本检查。第一次恢复在原始记录上原子绑定目录摘要，后续恢复沿用这一份回执，不复制到新 Key。已绑定目录变化、交付不确定、冲突、记录失效或发送前复核失败都会阻止续接。
- 开启后为新的工具搜索建立限时索引。Redis 每用户最多增加 128 条，最长 30 分钟。索引只含关联摘要和原记录的哈希键，不存工具参数、结果正文或对话内容。原记录仍受原容量、有效期和冲突保护。升级前或开关关闭期间缺失的记录无法补建，切换前已过期的历史也无法找回。

该功能只解决同一任务跨 Key 或分组时的工具搜索验证问题。新上游可能无法承接旧加密上下文，已完成的操作无需再次执行。

## 省略后发送校验与回放元数据（#823）

省略后的完整 `input` 仍受到发送前摘要保护。固定摘要之前先执行受限的回放元数据规范化：复用原 ID 校验清理不合规的条目 ID/非配对 call_id，移除 reasoning 的 output-only status；仅当请求明确 `store:false` 且 reasoning 有非空 encrypted_content 时，移除 rs_ 回放 ID、补齐缺省或 null 的空 summary。`store:true` 的有效 reasoning ID 保留。

这一步只在 Beta 确实省略旧历史时执行。后续请求仍须与固定快照一致；不会在发送前重新计算并覆盖可信快照。工具参数/结果、调用关联、数组顺序、数字精度和可读 reasoning 内容的改写仍拒绝；普通请求、Beta 默认值和 owner/交付保护不变。

如果后续一般兼容逻辑会删除整个 reasoning 或可读 reasoning.content，仍会拒绝该输入，而不是静默丢弃。此时服务器记录 `openai.encrypted_history_409_refused`、`stage=input_integrity`，不含正文、凭据或密文摘要，客户端错误码保持 `encrypted_agent_recovery_wire_changed`。并非所有历史形态都保证可恢复，未知供应商接受度需另行验证。

CI 使用真实 handler、隔离 Redis 和 localhost HTTP/WebSocket 假上游。五适配器回归保留同一客户端，执行 A 工具请求、管理员停用 A、B 复用已完成结果、后续工具验证和正常 terminal；另有关闭开关、无意图、B 不可用、交付未确认及 B 发送后断线的边界。远程 RED/GREEN 必须逐叶核验且不能含编译、panic、race、skip 污染；当前源码本身不代表这些检查已通过。真实供应商验收需要另行授权的隔离环境、两个受控账号和预算，不能用合成 CI 冒充。

## 重建后的发送表示

HTTP 重建请求会在原始可读快照验证通过后，按目标账号执行有限的 namespace、工具 schema、Lite 和手动时区转换，并在独立请求上下文中固定结果。OAuth 输出专用消息元数据在 OAuth 快照生成前移除；后续兼容处理不得再改变冻结的任务、工具参数或结果。完整性检查失败时，日志记录固定的 `http_projection_source`、`apikey_projection_source`、`oauth_projection_source`、`input_integrity` 或 `controls_integrity` 阶段，不记录内容或摘要。

API Key 账号开启普通透传时，重建请求使用原生 Responses 构造与交付流程；普通请求仍使用透传。其他尚不支持重建的账号路线在选号时排除，避免先选中再本地拒绝。WS 新连接首帧没有会话指针、但已有可读任务和原 owner 时，初次选号发现 owner 不可用也会进入一次有界重建。

HTTP 投影也在冻结前执行目标 OAuth 的搜索字段清理，以及当前权限和账号策略允许的生图工具参数规范化、桥接或剥离。后续原生构造重复执行这些转换时应保持幂等；可读任务、工具参数与已完成结果仍受保护。源快照不匹配时，拒绝日志增加 `input_changed` / `controls_changed` 布尔值，以区分内容和工具控制字段，不记录内容或摘要。该修复不会自动放开 owner 冲突或不确定交付。

重建或显式完整历史保护请求的正文在物理发送前不再按自动出口时区改写，以免验证后更改用户任务；HTTP 时区请求头仍可按出口更新，普通请求的自动时区行为不变。手动时区在 HTTP 重建投影中处理。缺少可读任务、未完成工具或交付不确定时继续停止，不以重新计算最终摘要掩盖变化。


### Issue854 integrated continuation checks

PR855 incorporates the fixed PR860 source (`591bb9b9b917c0df2ae8c59abed672c0cddf5c1c`) by an ordinary source merge. This does not imply a GitHub PR merge or a deployment. It retains the typed WS initial-owner availability check, fresh permission/billing/prompt checks, and terminal error persistence from PR855.

Native HTTP projection also applies the existing empty-base64-image sanitizer before freezing the projected representation. Readable text, tool declarations, completed results, their order, and exact JSON numbers remain protected. Final dispatch does not overwrite the source snapshot or waive integrity checks.

The synthetic acceptance matrix distinguishes configured manual timezone projection, automatic normalization on ordinary requests, and automatic egress headers with unchanged protected recovery bodies. API Key passthrough is a supported native recovery route; genuinely unsupported adapters are checked separately for refusal or selection of an eligible native account. The pre-coordination oracle and raw results are retained as historical evidence; they are not silently relabeled as current acceptance.
