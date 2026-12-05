# 用量与自助排障 UI 证据

入口 `/usage` → 错误请求 → 详情。CI `Usage troubleshooting evidence` 渲染真实 UsageView、用户错误表/详情、BaseDialog、CreateTicketDialog 与项目 CSS；API、认证、外壳、图表与剪贴板接收端使用虚构夹具。不会连接生产或提交工单。

截图及 evidence.json 上传到对应 head 的 Actions artifact，PR 正文回填可复核链接。包含固定生产基线的详情前图、用量入口、499 详情、工单草稿、390px 深色键盘复制、英文 HTTP200 断流及工单关闭状态。图片不提交源码仓库。

复用来源：`kiss-kedaya/sub2api@8c83596d01ad00fce5710bf11e2048799d15586d` 的 `errorBadges.ts` 499 判断/状态/消息格式化函数、`errorBadges.spec.ts` 三组行为测试，以及用户表/详情/筛选接线。原提交跨 19 个文件并依赖对方 Nuxt UI、TrafficPanel 和管理员监控；本 PR 定向移植用户范围，未声称完整 cherry-pick。适配时不覆盖后端分类、不把 499 一概归因客户、不吞含具体原因的错误消息，保留本 fork HTTP/2 错误脱敏。

用户详情白名单仅新增归属校验后的网关 request_id。诊断摘要不复制错误正文、消息、IP、UA、Key 名称、上游地址或凭据；工单沿用现有开关、配额和显式提交。费用说明不更改计费逻辑，也不根据错误码承诺退款或免费。

请求 ID 来源边界：`RequestLogger` 优先接受通过长度校验的客户端 `X-Request-ID`，缺失时生成 UUID；错误采集从 request context 取值并可回退响应头。因此用户详情出口再次校验：1–64 字节，ASCII 字母/数字起始，仅字母数字、点、下划线、连字符；已知凭据前缀和现有凭据专用脱敏器（不使用会误伤 UUID 的通用文本脱敏器）判定的内容不返回。非法值整项省略，不截断成另一 ID。任意不带特征的短秘密无法只凭形状识别，摘要仍要求用户核对后分享。既有用量 ID 展示未重写。

工单 summary 请求在卸载、KeepAlive 停用、用户切换、记录切换或开关关闭时失效；用户变化后隐藏旧详情的辅助面板，不让旧响应打开草稿或弹出错误。

本机获得验证授权后可复用同一脚本：显式设置 `USAGE_LOCAL_EVIDENCE=1`、`USAGE_EXPECTED_HEAD`、`USAGE_SCREENSHOT_DIR` 和 `PLAYWRIGHT_ROOT`；`evidence.json` 标记 `environment: local`，不能记为 GitHub CI 结果。依赖与浏览器必须已准备好，不由脚本安装或调用生产。

ID 口径：错误详情返回网关关联 ID；计费用量可能使用 `client:` 命名空间的客户端 ID 或专用媒体计费 ID，因此界面分别标注，不承诺可用同一字符串直接联表。费用结合时间、模型、分组核对，支持可用网关 ID 追踪链路。
