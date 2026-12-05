# 客户端移动操作与键盘回归

Refs #1177。AppLayout、SearchInput、DataTable 和 BaseDialog 保持现有组件，补充窄屏触摸尺寸、长内容换行、动态视口、安全区、搜索清空及弹层焦点循环。

来源为 kiss-kedaya/sub2api：
- c927789bc21479d110d30939444b7e05cefb2126：动态视口、触摸操作基线。
- 52b1468e7c0d21f9962e2f52c9491501abed4f66：弹层 footer 换行与安全区、关闭按钮触摸尺寸。

两笔提交均混合本仓库未采用的 Nuxt UI 或其他并行模块，因此只适配上述行为，未整笔 cherry-pick；搜索和焦点循环是本 fork 的补充修复。

截图由 `.github/workflows/customer-mobile-evidence.yml` 在隔离 Chromium 中生成，保存为当前 head SHA 的 Actions artifact，不把 PNG 提交 Git。真实组件 + 真实 Tailwind/CSS；虚构数据、仅 loopback，不能视为生产/真实支付或整个组合页面的业务验收。

验收：390px 明暗布局、长模型名、搜索清空/Enter/中文输入、Tab 循环和 Escape 返回、390×420 缩短视口模拟浏览器可视高度变化、reduced-motion。键盘高度模拟不是实体 iOS/Android 软键盘验收。各组合页面合入后仍需父任务联合验证。
