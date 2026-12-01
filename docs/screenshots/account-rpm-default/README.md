# 账号 RPM 编辑入口

以下附件保留作者的历史截图，来自真实 `EditAccountModal.vue`，使用虚构 OpenAI OAuth 账号、管理员和本地 API adapter；没有真实登录、后端保存或上游请求。本次仅整理证据引用，未重新渲染或执行动态验证。

- before：记录的组件来源为基线 `8369ce9fceea9015f70b96d546dc0d5ff7c32a81`。`SCREENSHOT_BEFORE` 仅替换该提交的 `EditAccountModal.vue`；共享组件、文案和 CSS 仍来自捕获时的工作树，并非整个基线源码树的渲染。
- after / disabled：记录来源为 `e5d06d52d9212a291fe1aba40e17c9ecc7ee1c29`；默认 200 位于分组计费倍率之后，另展示输入 0 的关闭状态。这些历史截图不代表本次修复提交的新渲染。
- 静态核对：`e5d06d52d9212a291fe1aba40e17c9ecc7ee1c29` 与原 PR head `95c73ea6bce1fbcdecf32de6fa5d3817619609ac` 的 `EditAccountModal.vue` blob 均为 `02c0fc4735f8666ca69ac9e5009890c7c6e71be8`。共享 `AccountRpmSettings.vue` 的 strict 占位符和中英文提示后续有调整；OpenAI OAuth 编辑入口直接使用独立输入框与 `editOpenaiHint`，不能将历史截图视为共享组件调整后的重新验证。
- 历史渲染环境：Vite dev server、Chromium、中文、1440×1050；原记录说明复用了已安装的前端依赖，未执行本地测试、lint、类型检查或构建。本次同样未运行这些检查，正式动态验收由父级通过远程 CI 完成。
- 脚本：[account-rpm-screenshot.mjs](../../../.github/scripts/account-rpm-screenshot.mjs)。从源码根目录执行；依赖前端包和独立 Playwright，设置 `PLAYWRIGHT_ROOT`，并将 `SCREENSHOT_DIR` 指向源码树外的目录，可用 `CHROMIUM_EXECUTABLE` 指定已安装浏览器；`SCREENSHOT_BEFORE=<sha>` 读取指定提交的实际编辑组件用于对比。
- 截图命令（供后续取证，本次未执行）：`PLAYWRIGHT_ROOT=/tmp/sub2api-rpm-browser/node_modules/playwright SCREENSHOT_DIR=/tmp/sub2api-rpm-shots CHROMIUM_EXECUTABLE='<已安装 Chromium 的路径>' node .github/scripts/account-rpm-screenshot.mjs`。
- [before.json](before.json) / [after.json](after.json) 保留原始 `head`、`scope`、`errors` 和 `blocked`，补充原生附件链接与 SHA-256。原始记录的 `errors` / `blocked` 均为空，仅代表当时脚本未记录浏览器异常或拦截到非本机请求，不是本次验证结果。

| 历史截图 | 原生附件 | SHA-256 |
| --- | --- | --- |
| before | [修改前](https://github.com/user-attachments/assets/21129b89-0cff-4c5b-9c0b-cfdab83368c4) | `4c0c6802cd2cd93a070dfed64a6ee1a18cba8828ee96ad9d6840350054190483` |
| after | [默认 200](https://github.com/user-attachments/assets/c2494173-4c62-46c7-964c-0127cc07e933) | `006a0ec17af4436f9b1769ecb600d6c96495af355677a9eb199f56a8c4f5179d` |
| disabled | [输入 0 关闭](https://github.com/user-attachments/assets/3e4019a5-3205-4926-8b0a-28c9b828ba5c) | `aef8ff43940180fd1e666a952d6b1ec847f667e17a88e1cbdc604d207bc47cf8` |

附件链接与校验值来自父级提供的 `native-assets.json`，与删除前本地 PNG 的 SHA-256 一致；附件下载字节核验由父级负责。本目录只保留文字说明和历史链接，原始 PNG 仍保存在[清理前提交](https://github.com/ranxi2001/sub2api/tree/95c73ea6bce1fbcdecf32de6fa5d3817619609ac/docs/screenshots/account-rpm-default)中，不重写 Git 历史。
