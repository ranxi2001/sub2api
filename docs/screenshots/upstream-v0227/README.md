# v0.2.27 实际组件截图验证

PR 对比图片应上传为 PR 原生附件。本目录仅保留验证说明；图片、采集 manifest 和附件链接均待维护者在本次整合后的 CI 完成后上传、核验并补录，目前没有可引用的原生附件链接。

外部提交 `bf6c08909ad79d81444c703ae5d6522ccc13b26e` 随附的采集清单标注源码 head 为 `1f1c6d086715deea63888ebe62cfe0fc37d9c445`，历史 baseline 为 `d6d99d04ded59b89df6505169090dc4d870b879d`。其 11 张 PNG、原始 manifest 和 README 已逐字备份至维护者证据目录 `external-bf6-ui/`，并记录 Git blob、SHA256 和大小；它们不是本次整合版本的新 CI 验收结果。

采集使用真实 Vue 组件、CSS 和中英文语言文件，虚构账号及精确 mock API；不验证真实登录、服务端保存或生产调用。脚本分别为 baseline 与 candidate 执行静态 Vite build/preview，避免 HMR 导航，同时要求实际组件和控件可见、布局稳定、严格诊断为空，并在截图前后复核同一次挂载与交互状态。实际 PNG 必须通过非空白像素门。

预期原生附件共 11 张：

- before：manifest、account，分别提供中文和英文（4 张）。
- after：manifest、account、excluded，分别提供中文和英文（6 张）。
- after：excluded 移动端暗色（1 张）。

每张图的采集 manifest 记录 before/after、场景、语言、实际源码 SHA、挂载身份、像素统计和 PNG SHA256。维护者应核对 toggle 状态、阈值区域、排除账号 chip 及实际图像，再补录原生附件链接；仅有 `passed=true` 不能替代图片审查。
