# 真实组件截图证据

由 `.github/workflows/group-quality-routing.yml` 在固定 PR head 渲染实际 `GroupQualityRoutingSettings.vue`、Toggle 与 NewFeatureBadge。使用虚构设置，无后台 API 或模型请求。

产物：`legacy-default.png`（默认关闭）、`quality-enabled.png`（键盘开启）、`disabled-mobile-dark.png`（主开关关闭、390px 暗色）、`verification.json`（head 与交互记录）。截图保存在 Actions artifact，PR 附对应链接；不是整页 Settings API 或生产流量验收。
