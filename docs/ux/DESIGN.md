# Sub2API UX 审计与设计约束

## UX Audit Findings

| 用户发生了什么 | 严重度 | 修复 | 状态 |
| --- | --- | --- | --- |
| Channels、Groups 和 Accounts 的筛选链接不一定能完整恢复 | 3 | 保存搜索、筛选、排序、页码和列设置到 URL | Channels、Groups、Accounts 已完成 |
| 复杂编辑保存失败或直接关闭时，用户需要自己判断草稿是否还在 | 3 | 保留 draft，按字段显示错误，提供 Retry 和 Discard 确认 | Channels、Groups 已完成通用草稿保护 |
| 修改优先级前不容易知道会影响多少账号或组 | 3 | 提交前显示影响数量，支持 Escape 取消和 Undo | pending |
| 长请求只显示普通 loading，无法区分慢、失败和未知结果 | 3 | 使用 Loading、Slow、Success、Refused、No answer、Retry | pending |
| 空数据和无权限状态共用同一类空白区域 | 2 | 区分 No data、No permission、Not configured，并给 CTA | pending |

## Microinteraction Inventory

| 操作 | 规则 | 反馈 |
| --- | --- | --- |
| 保存表单 | 只提交 dirty fields，重复点击复用同一请求 ID | Saving、Saved 或失败并保留输入 |
| 刷新列表 | 旧请求不能覆盖新筛选 | 局部 skeleton、更新时间、慢请求提示 |
| 删除或停用 | 显示影响范围，优先提供 Undo | 即时状态变化，未知时不能写成失败 |
| 支付结果 | 订单 ID 固定，回调未知时禁止重复下单 | Pending、Paid、Failed、Unknown |

## Channels 已落地的微交互

- 列表加载失败保留现有内容，并提供就地 Retry。
- 编辑表单保存失败保留输入，错误显示在对话框顶部。
- 关闭有修改的表单先显示 Discard unsaved changes，确认后才清理草稿。
- 路由离开、刷新或关闭标签页时保护未保存内容。
- 列表查询写入 URL，后退时根据 URL 恢复筛选并重新加载。

## Groups 已落地的微交互

- 搜索、平台、状态、专属筛选、分页和排序写入 URL。
- 浏览器后退或前进会恢复 Groups 列表条件。
- Groups 加载失败显示页面内错误条和 Retry，已有列表内容不会被清空。
- 创建或编辑分组有未保存修改时，关闭按钮会先显示 Discard 确认。

## Accounts 已落地的微交互

- 账号列表失败时保留页面骨架，不把错误变成空白表格。
- 错误条显示可执行的 Retry，重试成功后自动清除错误状态并恢复列表。
- 初始加载失败由页面处理，不产生未捕获的异步错误。
- 搜索、筛选、分页和排序写入 URL，返回或复制链接后会恢复列表条件。
- URL 恢复的排序会同步表头箭头，避免请求顺序和视觉状态不一致。

## Design Tokens

- 间距优先使用 4、8、16、24、32、48。
- 灰度先建立层级，再使用状态颜色。
- 状态不能只靠颜色，至少同时使用文字、图标或形状。
- 桌面表格和移动端卡片共享同一筛选状态。
