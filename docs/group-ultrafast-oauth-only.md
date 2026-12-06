# 分组强制 Fast / Ultra Fast：仅 OAuth

在管理员「分组管理」的新建或编辑弹窗中，「强制 Fast」和「强制 Ultra Fast」各自提供独立的「仅对 OAuth 账号生效」选项。OpenAI 和 Composite 分组均支持。

- 两个范围选项默认关闭，旧分组继续对所有符合条件的 OpenAI 账号应用相应强制策略。
- 勾选后，只有 `platform=openai`、`type=oauth` 的账号参与该项强制。API Key、Setup Token 和其他账号类型不参与。
- 两项范围分别设置：例如 Ultra Fast 仅 OAuth，而 Fast 不限定时，API Key 仍可被强制 Fast；两项都限定 OAuth 时，API Key 保留客户端档位，再由全局策略处理。
- 范围设置不筛除调度账号，也不禁止客户端自行请求 Fast 或 Ultra Fast。无需启用分组的「仅 OAuth 账号」调度限制。
- 对符合范围的请求，仍按 Ultra Fast 优先、Fast 回退的顺序处理。模型支持范围、GPT-6.2 的套餐/目录能力判断和全局 Fast/Flex 策略不变。
- 免费 Fast、免费 UltraFast 和计费倍率不变。关闭相应强制开关后，OAuth 范围选择保留但不生效；重新开启后沿用。

管理 API 字段：`force_openai_fast_oauth_only` 与 `force_openai_ultrafast_oauth_only`，布尔值，创建默认 `false`；更新省略保留当前值，显式 `false` 恢复所有账号范围。复制分组保留设置，切换到不支持的平台会清除设置。普通用户分组 DTO 不暴露这些管理策略。

迁移 `406_group_forced_tier_oauth_only.sql` 添加两个默认 `false` 的非空列。鉴权快照版本升级，旧缓存会重新加载；保存后新请求生效，已建立的 WebSocket 会话需要重连。升级时应覆盖所有接流量节点；回退二进制可保留新增列，但旧版本不识别范围限制，会恢复旧版强制行为。
