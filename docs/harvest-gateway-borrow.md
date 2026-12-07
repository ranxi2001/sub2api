# 网关借票已移除

跨账号借票已移除，包括后台 donor 复用、HTTP/WS 出口替换、目标验证、借票状态/历史/测试 API 及未使用的前端组件。已保存的 `cookie_pool` 与 `gateway.codex_gateway_pin` 不再启用业务借票；旧借票记录（`acquisition=reuse` 或 `source_account_id` 非零）不能作为可用票据重新载入。

完成本地授权并绑定静态代理的 OAuth 账号直接使用自己的会话和绑定出口。客户端的 `x-codex-turn-state` 不再触发票据/静态代理冲突，内部采集票据不会覆盖这类账号的会话。独立授权连接继续校验授权撤销/版本，实际发送沿用账号代理。

已发布数据库迁移与历史表保留，不自动恢复旧功能写入的账号暂停、模型屏蔽或分组状态。原账号自身的票据采集、WS 会话固定及自主票据调度仍独立存在，固定代理账号不加入采集号池。普通 OAuth、API Key 和 BPS 代理策略保持各自配置。

旧 `/api/v1/admin/accounts/astra-gateway/{status,history,test}` 已删除；`/admin/settings/astra-routing` 保留 WS/自身票据调度兼容，忽略旧借票配置。回退旧二进制可能重新启用数据库中旧的借票设置，回滚前须核对。无新增迁移；源码合并不代表生产部署。
