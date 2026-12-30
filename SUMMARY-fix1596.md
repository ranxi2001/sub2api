# #1596 自主回复的结构化引用回归测试

仅修改测试。`service.go` 和 `autonomous.go` 从来信 `message_scene.ext` 读取 `msg_idx`。`client.go` 用 `msg_id` 关联原消息，有索引时将它写入 `message_reference.message_id`。无键盘的 `chat` 和 `ambient_chat` 发送 `msg_type=0` 的纯文本。引用指向成员发出的消息，不能据此推断客户端发出了 @ 通知。原用例没有提供索引，现显式提供不同于消息 ID 的索引。

## 断言审查

基于 `ea0f924ed` 执行 `git grep -in qqbot-at-user HEAD -- '*test*' '*spec*'`，共 15 个文件、41 行。仅 `autonomous_integration_test.go` 有三处旧正向断言。测试桩保留完整出站 payload，`reply_test.go` 中的共享断言核对类型、原消息 ID、引用索引、无标签及完整正文。

- 原第 271 行 `TestAutonomousDirectNameUsesNormalQuotaAndProtocol` 的点名对话引用 Alice 的 `alice-idx`。模拟模型夹带其他成员标签，要求正文只剩“普通回答”。
- 原第 286 行同一测试的 Responses 自主回复引用 Bob 的 `bob-idx`。即使启用 `MentionUser`，纯文本也只保留“可以先看看错误日志。”。
- 原第 314 行 `TestAutonomousNameAnywhereUsesNormalChat` 逐条核对 Alice 六条消息各自的引用和清洗后的“普通回答”，避免重复昵称误用上一条引用。保留去重和配额检查。
- 原第 147 行仍检查无标签，仅适配完整 payload 的读取方式。

其余命中均保留。公告单测检查非法输入，公告集成测试和通知、排行榜测试检查发送方前缀。频道状态、客户端、自定义命令（单测及集成）、邮箱绑定、群消息、帮助、交互和奖励测试检查 Markdown 前缀或其抑制。`reply_test.go` 原有用例覆盖清洗输入、分段、纯文本无标签及 Markdown 前缀。

## 验证

使用本机 PostgreSQL 18 独立实例，通过 Unix socket 配置 `QQBOT_TEST_DSN`，每个数据库用例单独建 schema。以下命令在 `backend` 执行。

```bash
pattern='^TestAutonomous(DirectNameUsesNormalQuotaAndProtocol|NameAnywhereUsesNormalChat)$'
go test -tags=integration ./internal/qqbot -run "$pattern" -count=2 -v
go test -tags=integration ./internal/qqbot -count=1 -v
go test -tags=unit ./internal/qqbot -count=1 -v
```

修改前使用相同筛选条件运行一次，两项分别在原第 271、314 行失败，实际正文均为“普通回答”。

修改后两项目标各通过 2 次（共 1.863 秒）。包级 integration 通过 536 项（324.150 秒），unit 通过 257 项（45.190 秒），均按顶层用例计，退出码均为 0。两套全量命令均未设置过滤器，唯一自动跳过的是需显式启用和专用凭据的付费 `TestQQBotImageIntentSemanticEval`。数据库测试无跳过。测试实例已停止。

## 自查

- `gofmt -l` 无输出，`git diff --cached --check` 通过。原自主回复测试文件净减 2 行，未修改生产逻辑、路由、接口、迁移或管理界面。
- 对暂存 diff 执行 `grep -Ei` 检查域名、URL、IP、内部绝对路径和凭据。上下文仅命中既有示例网址，新增行无运营方域名、内部 IP、部署路径或凭据。
- Codex（GPT-6，推理强度未知，环境未显示）参与链路分析、测试修改、验证与总结。
