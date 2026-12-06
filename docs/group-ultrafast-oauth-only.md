# 分组强制 Ultra Fast：仅 OAuth

在管理员「分组管理」的新建或编辑弹窗中，开启「强制使用 Ultra Fast」后，可开启「仅对 OAuth 账号生效」。OpenAI 和 Composite 分组均支持此选项。

- 默认关闭，旧分组继续对所有符合条件的 OpenAI 账号强制 Ultra Fast。
- 开启后，只对 `platform=openai`、`type=oauth` 的账号强制 `service_tier=ultrafast`。API Key、Setup Token 和其他类型不参与这项强制。
- 这是强制策略的适用范围，不是账号筛选条件，也不禁止其他账号接收客户端指定的 Ultra Fast。无需启用分组的「仅 OAuth 账号」调度限制。
- 「强制 Fast」仍独立生效：同时启用时，未被强制 Ultra Fast 的 OpenAI 请求按原有逻辑使用 `priority`。全局 Fast/Flex 策略仍可过滤、阻止或重写档位。
- 模型支持范围和 GPT-6.2 的账号套餐/目录能力判断不变。免费 Fast、免费 UltraFast 和计费倍率不变。
- 关闭强制 Ultra Fast 后，OAuth 范围设置保留但不生效；重新开启后沿用。

管理 API 字段：`force_openai_ultrafast_oauth_only`，布尔值，创建默认 `false`；更新时省略表示保留当前值，显式 `false` 表示恢复所有账号范围。复制分组保留此设置，切换到不支持的平台会清除此设置。普通用户分组 DTO 不暴露该管理策略。

迁移 `406_group_ultrafast_oauth_only.sql` 添加默认 `false` 的非空列。鉴权快照版本升级，旧缓存会重新加载；保存后新请求生效，已建立的 WebSocket 会话需要重连。升级时应覆盖所有接流量节点，旧二进制不识别此限制；回退二进制虽可保留新增列，但会恢复旧版强制范围。
