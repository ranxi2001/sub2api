# 当日 OAuth IP 使用次数

来源：GitHub Actions [OAuth initial static proxy / 47603329183](https://github.com/ranxi2001/sub2api/actions/runs/47603329183)，源码 `fb07af06a7ce7d418d13c8389771ff68ab277291`。

实际 `OAuthInitialProxyPool.vue` 组件，虚构代理 API，中文桌面与移动端。0 表示当天尚未选中，3 表示已选中三次；绑定账号数是独立列。已目视核对文字、数值及移动端换行。该组件截图不代表 IP 管理整页导航、真实 OAuth 或生产验收。

命令：`PLAYWRIGHT_ROOT=<runner-temp>/proxy-browser/node_modules/playwright PROXY_SCREENSHOT_DIR=<workspace>/evidence/proxy-ui node .github/scripts/oauth-initial-proxy-browser.mjs`。流程内 10 个组件测试通过，截图步骤通过。

同步 production 的提交 `5e3bd87b33b83dfcba72fbe1dc659df64a3abfda` 没有修改本组件和次数列文案；整合后的 CI 另行核对。
