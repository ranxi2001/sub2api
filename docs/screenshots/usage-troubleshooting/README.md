# 用量与自助排障 UI 证据

入口 `/usage` → 错误请求 → 详情。CI `Usage troubleshooting evidence` 渲染真实 UsageView、用户错误表/详情、BaseDialog、CreateTicketDialog 与项目 CSS；API、认证、外壳、图表与剪贴板接收端使用虚构夹具。不会连接生产或提交工单。

截图及 evidence.json 上传到对应 head 的 Actions artifact，PR 正文回填可复核链接。包含固定生产基线的详情前图、用量入口、499 详情、工单草稿、390px 深色键盘复制、英文 HTTP200 断流及工单关闭状态。图片不提交源码仓库。

复用来源：`kiss-kedaya/sub2api@8c83596d01ad00fce5710bf11e2048799d15586d` 的 `errorBadges.ts` 499 判断/状态/消息格式化函数、`errorBadges.spec.ts` 三组行为测试，以及用户表/详情/筛选接线。原提交跨 19 个文件并依赖对方 Nuxt UI、TrafficPanel 和管理员监控；本 PR 定向移植用户范围，未声称完整 cherry-pick。适配时不覆盖后端分类、不把 499 一概归因客户、不吞含具体原因的错误消息，保留本 fork HTTP/2 错误脱敏。

用户详情白名单仅新增归属校验后的网关 request_id。诊断摘要不复制错误正文、消息、IP、UA、Key 名称、上游地址或凭据；工单沿用现有开关、配额和显式提交。费用说明不更改计费逻辑，也不根据错误码承诺退款或免费。
