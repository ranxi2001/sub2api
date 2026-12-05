# 客户导航与最终组合验收

`customer-navigation-evidence.mjs` 对固定基线和候选归档分别渲染真实 AppSidebar 及子组件、CSS、语言包；虚构 store/API，不能证明整页集成。

`customer-flow-evidence.mjs` 补充最终组合验收。它只服务外部已构建的完整 dist，保留真实 App、router、stores、布局及异步语言/页面包，不修改源码、不 alias 组件，不自行 build。浏览器仅允许此本机静态服务的已列文件和显式登记的 mock API；未登记 API、写操作、外部请求均使验收失败。唯一允许的写操作为用户点击的虚构兑换，绝不会访问实际服务或支付。

父协调者完成固定整合提交的构建后提供 `CUSTOMER_FLOW_SOURCE`、`CANDIDATE_SHA`、`DIST_DIR` 和 `DIST_SOURCE_SHA`。后两个 SHA 必须相同且与源码树 HEAD 相等；脚本把全部 dist 文件摘要写入 manifest，构建产物与源码关系来自父协调者明确提供的构建记录，不用测试目录 HEAD 冒充构建来源。

```bash
CUSTOMER_FLOW_LOCAL=1 \
CUSTOMER_FLOW_SOURCE=/absolute/path/to/fixed-integration-tree \
CANDIDATE_SHA=<full-integration-sha> \
DIST_DIR=/absolute/path/to/prebuilt-dist \
DIST_SOURCE_SHA=<full-integration-sha> \
PLAYWRIGHT_ROOT=/tmp/sub2api-1177-local/browser/node_modules/playwright \
EVIDENCE_DIR=/tmp/sub2api-1177-local/01-flow \
node .github/scripts/customer-flow-evidence.mjs
```

脚本只启用一个 Chromium，静态服务监听 `127.0.0.1:4197`。输出 `manifest.json`、SHA 绑定的原始 PNG；PNG 不入 Git，由父协调任务上传 PR 附件。本机结果标记 `local-authorized`，不能称为 GitHub Actions 产物。

三组场景：中文桌面暖橙浅色、390px 暖橙暗色、英文桌面暖橙暗色。每组操作真实侧栏，完成 `/dashboard → /connect → /billing → /usage`：仪表盘和侧栏同一消费快照、选 Codex 和现有 Key、打开原配置弹窗、查看原订单组件、键盘切换原兑换表单并模拟一次兑换、验证账单与侧栏余额同步、打开用量错误详情。另验主题切换不发业务请求、刷新保留主题、无裸新 i18n key、无页面横向溢出及零 pageerror/console error。

边界：模拟认证与 API 响应仅用于客户端交互；不是实际登录、数据库、支付、上游请求或生产验收。状态为成功必须同时满足 manifest.passed=true、errors/unexpected/external 均空，且人工查看原图。构建失败或缺少最终 dist 时不运行，更不能填写通过。
