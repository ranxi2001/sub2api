# 模型广场 V2：资料、调用示例、筛选和分享

本页说明模型广场 V2 的模型资料、调用示例、筛选排序和分享链接。V1 页面没有变化。价格、展示资料和扩展计费见[模型资料、发布和扩展计费](model-catalog-controls.md)。

截图使用虚构站点和流量：[列表与筛选](model-plaza-details/list.webp)、[合页前的模型资料](model-plaza-details/facts.webp)、[怎么调用](model-plaza-details/usage.webp)、[手机端](model-plaza-details/usage-mobile.webp)、[后台编辑模型参数](model-plaza-details/admin.webp)。

## 客户能看到什么

- **卡片和表格**：图标优先使用管理员指定的图标，其次使用模型厂商标志。没有对应标志时展示厂商简称，缺少厂商信息时沿用平台图标。列表展示上下文长度、可输入和可生成的类型、模型能力。站点开启“分组性能”时，还会显示当前报价分组最近 24 小时的成功率、首字延迟和输出吞吐（TPS）。总请求不足 10 次时不显示列表实测数据。
- 打开**价格与资料**即可对照各推理强度的评测、模型参数和完整分组报价，包括阶梯、分时等计费规则。分组实测数据随各组报价展示。先看本站实测、第三方评测和报价，向下滚动查看参数及各档评测。
- **怎么调用**：先选分组，再选接口，得到请求地址和 cURL、Python、JavaScript 示例，可以切换流式输出。示例里只有占位的 `YOUR_API_KEY`，不会带出真实 Key。
- **筛选**：分组、厂商、平台、能力（可多选，需同时满足）、输入类型、上下文长度、接口、计费方式、标签。厂商和平台一一对应时只显示平台。
- **排序**：名称、分组数、输入价、输出价、按次价、上下文、近 24 小时使用量、成功率、首字延迟、评测分数和输出速度。没有数据的模型排在最后，没有任何数据的排序项不出现。
- **分享**：筛选、排序、打开的模型和页签都写在地址里。复制地址或点“分享”，对方打开后看到同样的内容。旧的 `tab=facts` 链接会打开“价格与资料”，重新分享时省略默认页签。链接指向的模型对方无权查看时，页面会提示，不会显示空白。

## 接口按什么判断

每个分组展示的接口与网关的放行规则一致，例如：

| 情况 | 展示的接口 |
| --- | --- |
| OpenAI 分组 | Responses、Chat Completions、Gemini；开启 Messages 调度后加上 Claude Messages |
| Claude、Gemini、国内多协议平台分组 | 四种文本接口都展示，原生接口排在最前 |
| 聚合分组 | 只有 Gemini 类模型展示 Gemini 接口 |
| 分组关闭了部分接口 | 只展示[对客户开放的接口](api-format-conversion.md) |
| 图片、视频模型 | 分组允许图片生成才展示；MiniMax H3 看分组是否设置了 H3 价格 |
| 仅限 Claude Code 或 Codex 的分组 | 不给代码示例，改为提示用对应客户端 |
| 仅流式分组 | 流式输出固定开启 |

语音合成、转写和重排模型暂时没有示例。

## 资料从哪里来

同一个字段按下面的顺序取第一个有值的来源：

1. 管理员在价卡里填写的模型参数。
2. 价格文件（在线同步的文件优先，其次是程序自带的文件）。
3. 评测资料（后台在线同步快照优先，叠加在程序自带的 `benchmarks.json` 之上）。

只按对外的模型 ID 查找。映射到的上游模型不会出现在页面或接口里，因此自定义名称的模型需要手动填写参数。

第三方评测分数和输出速度来自 [Artificial Analysis](https://artificialanalysis.ai)，经 [newapi-model-kb](https://github.com/shirosoralumie648/newapi-model-kb)（CC BY 4.0）整理。页面会注明来源、版本和日期，修改页面时需要保留。列表和详情摘要按指标取各推理强度下的最高值，与排序一致。各项最高值可能来自不同档位，详情页按推理强度逐行展示。缺失项用“—”表示，tok/s 表示每秒输出的 Token 数。分数只用于展示和排序，不参与计费和调度。

**本站实测 TPS** 来自分组监控接口，按成功请求的输出 Token 总数除以总响应秒数计算，包含首字等待，耗时越长的请求权重越高。列表和详情摘要使用对应报价分组的近 24 小时数据，分组状态页也可按小时查看。每个统计窗口需有至少 10 次成功请求，且参与汇总的各小时输出和耗时有效、耗时样本数与成功数匹配。否则省略 TPS，不会用第三方评测速度补齐。按评测速度排序仍使用第三方数据。

## 管理员可以做什么

- **关闭评测分数**：“系统设置 → 功能 → 模型广场”里的“展示第三方评测分数”，默认开启。关闭后分数不再下发，上下文等参数照常展示。对应设置 `model_plaza_scores_enabled`。
- **补充或修正参数**：在 `/admin/price-catalog` 编辑模型，勾选“配置广场展示资料”，在“模型参数”里填写。输入框会显示自动识别的值，留空就沿用；类型和能力点选后变为自定义，可以恢复自动识别。
- **找出缺资料的模型**：价卡列表勾选“缺少模型参数”。

模型参数只影响展示，不会改变计费、上下文限制或模型权限。

## 更新评测资料

### 后台在线拉取与定时检测（推荐）

在 `/admin/price-catalog` 页面顶部的「第三方评测资料」卡片中，管理员可以配置评测来源并手动点击「立即获取更新」，或开启定时自动检查（60 分钟至 30 天）：

- **Artificial Analysis API（免费档 / Pro）**：填写官网申请的 API Key，通过 `x-api-key` 分页拉取最新模型智力、编码、Agent 指数和输出速度。
- **newapi-model-kb / 自定义 HTTPS JSON**：支持 `benchmarks.json`、`newapi-model-kb` 的 `models.json` 或 Artificial Analysis JSON 格式。自定义域名需在 `security.url_allowlist.pricing_hosts` 白名单中（`artificialanalysis.ai` 和 `raw.githubusercontent.com` 默认放行）。
- **叠加与回退**：同步快照保存在系统设置 `model_benchmarks_snapshot` 中并叠加在内置 `benchmarks.json` 之上（新模型新增、已有模型更新分数并保留内置上下文/模态信息），多节点约 30 秒自动热加载；随时可在配置弹窗点「恢复内置评测」清回内置数据。

对应管理接口（均为管理员权限，配置保存和同步均带 `revision` 并发校验，接口响应永不返回原始 API Key）：

| 接口 | 用途 |
| --- | --- |
| `GET /api/v1/admin/price-catalog/benchmarks` | 查看当前生效评测版本、来源配置与同步状态 |
| `PUT /api/v1/admin/price-catalog/benchmarks` | 保存评测来源、密钥、自动检查周期或恢复内置数据 |
| `POST /api/v1/admin/price-catalog/benchmarks/sync` | 立即拉取并热更新评测快照 |

### 离线重建内置文件

```bash
cd backend/internal/service/modelfacts
python3 update.py /path/to/models.json
```

脚本读取 newapi-model-kb 的 `models.json`，重写 `benchmarks.json`。价格和评语不会写入。
