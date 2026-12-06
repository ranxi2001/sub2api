# 每日 IP 用尽提示

GitHub Actions 47613125752，源码 `169d6afc713f4567ed0eadaab17a5ecf11546769`。真实 OAuthInitialProxyPool / Axios 客户端 / Toast 组件，mock 409 管理接口；46 个前端测试通过，截图已目视核对。仅隔离组件预览，不代表生产或完整 OAuth 验收。表内历史次数3表示旧版留下的记录，新逻辑不会继续选择该IP。

命令见 `.github/workflows/oauth-initial-static-proxy.yml`，脚本 `.github/scripts/oauth-initial-proxy-browser.mjs`；“模拟 IP 池耗尽”按钮仅存在于截图夹具，不在产品中。
