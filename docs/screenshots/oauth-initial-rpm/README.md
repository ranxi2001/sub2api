# OAuth 自动配置 RPM 与账号编辑默认值

- 自动配置 → OAuth 账号首次配置：仅 OpenAI 展示 RPM，默认 200；0 关闭。只在首次配置已启用时应用于新建/导入账号，既有账号不追溯更新。
- 账号管理 → 编辑：分组计费倍率后，缺少配置时默认 0；已有正数或 0 保留。
- before：基线 `2c8e02c5ebf0125787dee1a4866cf35a13d1c3b6` 的实际组件；after：`1ff49b892` 的实际组件。后续只修正截图滚动位置，不改变 UI 实现。
- 真实 `AutoConfigView` / `EditAccountModal`，使用虚构管理员、账号、配置和本地 API adapter。自动配置页仅替换布局外壳；没有生产、真实后端保存或上游请求。
- Vite 开发服务器、Chromium、中文、1440×1050。复用已安装前端依赖；没有运行本地构建、类型检查或测试。
- 运行脚本：源码根目录下设置 `PLAYWRIGHT_ROOT`、`SCREENSHOT_DIR`、`CHROMIUM_EXECUTABLE`，执行 `node .github/scripts/oauth-initial-rpm-screenshot.mjs` 和 `node .github/scripts/account-rpm-screenshot.mjs`；对比图加 `SCREENSHOT_BEFORE=2c8e02c5ebf0125787dee1a4866cf35a13d1c3b6`。自动配置脚本仅将指定提交的实际页面源码作为 before，其他依赖使用当前源码；不是完整旧版本验收。
- 本次路径：Playwright `/tmp/sub2api-rpm-browser/node_modules/playwright`，自动配置截图 `/tmp/sub2api-oauth-auto-rpm-shots`，账号编辑截图 `/tmp/sub2api-oauth-edit-rpm-shots`。Chromium 为本机已有版本。
- `auto-before.json` / `auto-after.json` 记录来源与浏览器结果；无页面异常或外部请求。
