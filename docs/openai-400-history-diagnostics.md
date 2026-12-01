# OpenAI 400 历史恢复诊断

上游明确拒绝加密内容时，原生 HTTP Responses 的既有恢复流程会把判定写入 Ops 上游尝试记录的 `encrypted_history_400`。`decision=no_eligible_history` 表示历史转换未应用，不代表调用方没有发送历史，也不能单凭该标签判断账号失效。

新增可选 `subreason` 只保存固定分类，不记录请求正文、字段名、密文、内容摘要、会话标识或账号凭据。旧记录缺少该字段时保持未知；不要从当前配置推断历史请求触发的具体条件。

| `subreason` | 解释 |
| --- | --- |
| `invalid_json` | JSON/UTF-8 或重复键校验不通过 |
| `provider_pointer` | 输入仍引用供应商会话/响应指针 |
| `input_not_array` | 转换入口没有得到数组 input |
| `provider_reference` / `provider_compaction` | 输入含引用项或压缩历史，当前转换不能完整恢复它 |
| `current_task_missing` / `current_task_unreadable` | 当前规则没有识别到任务边界或其可读文本 |
| `ciphertext_not_string` / `ciphertext_item_unsupported` | 密文字段类型或所属项不受支持 |
| `current_reasoning_ciphertext` / `current_agent_ciphertext` / `current_other_ciphertext` | 密文位于当前规则认定的任务边界或其后；类别分别为 reasoning、agent_message、其他 |
| `reasoning_field_unsupported` / `reasoning_content_unsupported` / `reasoning_part_unsupported` | reasoning 的字段、内容容器或内容片段不受支持 |
| `agent_content_unsupported` | 历史 agent_message 的内容形状不受支持 |
| `current_part_ciphertext` | 当前任务或其后的内容/工具结果片段仍含密文 |
| `no_ciphertext_converted` | 没有实际转换任何密文 |
| `serialization_failed` | 转换结果无法编码 |

分类按恢复代码的检查顺序记录第一个拒绝分支，不枚举同一输入全部问题。它只解释平台为什么没有准备替代请求，不能证明上游为何拒绝密文。`applied=true` 同样只表示准备了替代请求，是否发出和完成必须关联实际尝试、终态与用量。

本变更保留既有恢复开关、默认值、任务/所有权校验、单账号重试预算和原始错误返回。拒绝时仍返回原请求字节，不能为了消除 400 删除当前任务、压缩历史或已完成工具结果。新增原因需要同步维护输出白名单及回归测试；未知值在写入/读取 Ops 时丢弃。

回归位于 `backend/internal/service/openai_400_history_diagnostics_test.go`，包含结构分类、部分转换后的原文保护、HTTP 流式/非流式尝试记录、旧记录兼容及脱敏。真实请求触发哪一分支需从运行了本变更的实例取证，合成 fixture 不等于线上复现。
