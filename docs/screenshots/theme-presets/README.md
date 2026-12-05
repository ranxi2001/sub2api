# 五套预制主题

页头「外观与主题」提供暖橙、青绿、海蓝、柔紫、石墨。调色板及明暗模式分别保存到当前浏览器；两项都可选择站点默认。旧 `theme=light/dark` 偏好继续有效。站点没有配置时采用青绿，字体仅使用本机字体与系统回退，不请求外部字体。

主管理员在设置 → 外观设置中调整站点默认，访客选择优先。保存只写改变的字段；未保存预览离开面板时恢复。自定义字体未内置字体文件，未安装时使用系统字体。

CI `Theme presets UI evidence` 在固定 PR head 实际编译 AppHeader、ThemePicker、ThemeCustomizer 和 TokenUsageTrend，使用虚构数据及本地 Axios adapter。覆盖 5×2 主题、390px/1280px、刷新恢复、系统切换、保留筛选、无额外请求以及管理员局部保存。基线为 acc68be3e3aa885a09dcf200836ed88f04bf9c01。结果与图片存为 CI artifact，PR 提供链接；组件证据不等于完整页面、真实后端或生产验收。
