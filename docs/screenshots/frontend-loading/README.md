# 按需加载与复测方法

来源：kiss-kedaya/sub2api 的 672e62f2af972cd9aba3d645be4dd0aa8f72f729。
该提交含 Nuxt UI、分站和白标依赖，当前实现只适配语言作用域、并发加载去重及按路由保留第三方依赖的原则，不声称完整 cherry-pick。

- `core.ts` 加载公共入口和全局提示；`console.ts` 加载客户与共享组件文案（含沿用的 admin.users/usage/groups 等键）；`adminLazy.ts` 只在管理员或观察员登录后加载完整管理文案。
- 完整 `index.ts` 留给测试和明确调用 `loadLocaleMessages` 的旧集成；`initI18n()` 保留完整加载默认值，SPA main 显式传入 core。运行时入口使用 `loadLocaleScopes`，不静态导入完整目录。
- 新客户命名空间接入 `console.ts`；公共入口所需翻译同时加入 `core.ts`。管理命名空间接 `admin/index.ts`。新增页面默认进入 console 作用域，避免漏加载。
- 加载失败不标记为成功，后续调用可重试；相同语言/作用域合并并发，语言切换等待期间加入的新作用域也会载入。保留既有语言存储键、切换刷新行为和 Go 内嵌 SPA 输出路径。
- `xlsx` 与共享 VueUse 分开；不再把所有路由的第三方依赖强制合为首屏 vendor-misc。

CI `Frontend loading evidence` 固定基线 acc68be3e3aa885a09dcf200836ed88f04bf9c01 与当前 PR head，同一 Ubuntu/Node 22/pnpm 9/Chromium 构建并运行实际 `/login`、`/model-plaza` 页面。接口仅使用合成公开设置及空模型目录；没有登录提交、真实客户数据或付费请求。

Artifact 的 `report.json` 记录入口静态依赖 gzip、每语言三次冷启动请求数/JS CSS gzip/邮件输入框可交互时间、实际文件列表及截图。gzip 为每文件 level 9 的离线字节数，服务端未开启 gzip；交互时间是输入框填写读回时间，不是标准 Lighthouse TTI，不外推至生产网络。截图随 CI artifact 提供，不把对比 PNG 放入源码；PR 补充对应运行链接与结果。
