# 账号 RPM 编辑入口

截图来自真实 `EditAccountModal.vue`，使用虚构 OpenAI OAuth 账号、管理员和本地 API adapter；没有真实登录、后端保存或上游请求。

- before：基线 `8369ce9fceea9015f70b96d546dc0d5ff7c32a81` 的实际编辑组件。
- after / disabled：`e5d06d52d9212a291fe1aba40e17c9ecc7ee1c29`；默认 200 位于分组计费倍率之后，另展示输入 0 的关闭状态。后续仅补截图、脚本和共享组件文案，编辑界面源码未变化。
- 渲染环境：Vite dev server、Chromium、中文、1440×1050；复用本机已安装的前端依赖。未执行本地测试、lint、类型检查或构建，正式验证交由 CI。
- 脚本：`.github/scripts/account-rpm-screenshot.mjs`。从源码根目录执行；依赖前端包和独立 Playwright，设置 `PLAYWRIGHT_ROOT`、`SCREENSHOT_DIR`，可用 `CHROMIUM_EXECUTABLE` 指定已安装浏览器；`SCREENSHOT_BEFORE=<sha>` 读取指定提交的实际编辑组件用于对比。
- 截图命令：`PLAYWRIGHT_ROOT=/tmp/sub2api-rpm-browser/node_modules/playwright SCREENSHOT_DIR=/tmp/sub2api-rpm-shots CHROMIUM_EXECUTABLE='<已安装 Chromium 的路径>' node .github/scripts/account-rpm-screenshot.mjs`。
- `before.json` / `after.json` 记录截图来源、浏览器异常和外部请求拦截情况。没有浏览器异常或外部请求。
