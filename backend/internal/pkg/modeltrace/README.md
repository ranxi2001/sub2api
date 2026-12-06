# 内置模型指纹

管理员入口沿用 ModelTrace 名称。评分器和参考快照更新为 [Ikaleio/lm-detector](https://github.com/Ikaleio/lm-detector/tree/59ce13d1d206f29d980a9c2f8e494d7dee36402a)，固定提交 `59ce13d1d206f29d980a9c2f8e494d7dee36402a`。原始方法来自 xqy2006/ModelTrace，两者的 MIT 许可证保留于本目录及 `internal/lmfpd/LICENSE`。

- 参考库生成时间：2026-12-01T21:38:30.595Z；80 个指纹身份、3,457 条回答，包括 Fable 5.2、GLM-5.4、Kimi K3.1 Pro 和 GPT-6.2。
- `internal/lmfpd/{features,ranker,codec,analysis,challenge}.go` 与 `templates.json` 取自固定提交的 Go SDK；`lmfpd.go` 仅保留其评分类型、Analyze、挑战生成入口及数据绑定校验，新增内存加载器，按本仓库 Go 规范处理错误文案、strings.Builder 返回值及三次幂表达式；评分公式与权重不变。未引入 SDK 的采集、远程下载、缓存刷新或网络依赖。
- `data/shared_detector.bin` 是上游原始冻结产物。`data/unified_bank.json` 只保留 Go SDK 实际读取的 built_at 和模型 id/display_name/family/family_name/response_count，避免嵌入不用的完整参考矩阵。
- `data/manifest.json` 保存来源、原始库、参考文件、精简库和检测器 SHA256。加载时校验内嵌文件摘要、模型数量及检测器绑定；不会联网更新，也不会运行 Python。
- 多语言三题挑战和共享评分器沿用上游实现。每条回答只评分前 N 个有效数字。三份有效回答才计算库内校准概率；一至两份只给排名，probability 为 null；序列形态检查失败时 decision 为 not_model，不给候选。
- `testdata/lm-detector-parity.json` 来自该提交的公开参考回答，期望值由同提交 Python SDK 在同一冻结产物上离线生成，覆盖 Fable 5.2、GLM-5.4、GPT-6.2 Astra、DeepSeek、部分样本与序列拒绝。仅验证跨语言实现一致性，不是独立准确率或供应商身份验证。

更新时应固定新的源码提交，逐文件比较 SDK 算法，导出上述精简字段，复制冻结检测器并重算 manifest 摘要及公开参考回归。不能只替换模型列表、沿用旧检测器或旧校准。数据随应用重新构建和发布；二进制回滚同时回退评分器和快照，不涉及数据库迁移。

概率始终是参考库内的相对概率，不包含未知模型，也不能用作身份认证、降智判定或自动封禁依据。请求模型与参考标签是不同命名空间：参考标签使用小数点（如 claude-fable-5.2），不会重写账号映射中的 claude-fable-5-2。
