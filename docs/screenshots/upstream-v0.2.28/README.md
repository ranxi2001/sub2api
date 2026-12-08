# v0.2.28 界面证据

实际 CreateAccountModal、仓库 CSS 和本地 mock 管理 API；虚构管理员，无生产请求。原采集提交、基线及附件见 manifest.json。截图不是当前 head 的新渲染；已核对相关组件未变化。窄屏图片仅展示滚动后的月额度控件，不能单凭该图识别所选平台。前端主 CI 负责组件交互回归；这些截图不证明后台配置写入或真实上游可用。

按贡献规范，对比 PNG 使用 PR #1233 的 GitHub 原生附件，源码仅保留说明与链接。

- [before.png](https://github.com/user-attachments/assets/cd0d768d-a7a7-457a-b455-621692c77cbf)
- [ollama-credits.png](https://github.com/user-attachments/assets/92584ded-4b3c-42c3-8b0a-69ec87aa743f)
- [codex-compression.png](https://github.com/user-attachments/assets/d363969a-7ff0-4aa5-88ac-60bcb52674c3)
- [ollama-entry.png](https://github.com/user-attachments/assets/e09e94d6-f211-4768-a07b-68ad20f68e29)
- [ollama-credits-dark.png](https://github.com/user-attachments/assets/e48733cb-fc86-47dd-8181-f0caff66e7a3)
- [ollama-credits-mobile.png](https://github.com/user-attachments/assets/1e35f34d-e136-4860-9076-2bfc52370428)

复用脚本：`.github/scripts/upstream-v028-account-preview.mjs`；`PLAYWRIGHT_ROOT` 指向已安装的 playwright-core。
