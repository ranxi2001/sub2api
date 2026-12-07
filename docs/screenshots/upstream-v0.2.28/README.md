# v0.2.28 界面证据

实际 CreateAccountModal、仓库 CSS 和本地 mock 管理 API；虚构管理员，无生产请求。来源及基线见 manifest.json。已核对截图对应的 CreateAccountModal 从来源提交到本轮候选没有变化，并目视检查 Ollama 模式/额度及 Codex 压缩界面。前端主 CI 负责组件交互回归。截图不证明后台配置写入或真实上游可用。

复用脚本：`.github/scripts/upstream-v028-account-preview.mjs`；`PLAYWRIGHT_ROOT` 指向已安装的 playwright-core。
