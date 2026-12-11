# GPT-6.3 Astra 默认价卡

2026-12-11 核对 [模型文档](https://developers.openai.com/api/docs/models/gpt-6.3-astra) 与 [官方定价页](https://developers.openai.com/api/docs/pricing)。目前只登记已公布的 `gpt-6.3-astra`，不推定 6.3 Sol、Pro 或其他型号的价格。

价格单位为 USD / 1,000,000 tokens，未应用用户、分组或渠道倍率：

| 项目 | Standard：输入上下文 ≤272,000 | Standard：输入上下文 >272,000 |
| --- | ---: | ---: |
| 普通输入 | 8 | 16 |
| 缓存读取 | 0.40 | 0.80 |
| 缓存写入 30 分钟 | 10 | 20 |
| 缓存写入 12 小时 | 20 | 40 |
| 输出 | 40 | 60 |

长上下文档位按普通输入、缓存读取与缓存写入的总量判断，严格超过 272,000 后对整次请求生效；沿用账号/分组长上下文开关和显式区间价格的优先级。Fast（`priority` / `fast`）沿用同档位 Standard ×2。GPT-6.3 Astra 不加入 Ultrafast 支持列表，也不继承 GPT-6.2 的 Ultrafast 促销或订阅长上下文豁免。

打包目录与内置兜底均包含价卡；远程目录缺项时仍能使用本地默认价。显式目录条目、别名条目及渠道定价继续优先，包括显式零缓存写价。计费识别兼容 provider 前缀、已知推理强度、日期和 compact 后缀；不因此变更模型路由、推理参数、账号白名单或 Codex 模型目录。

官方另列 Batch 为 Standard ×0.5，符合条件的 Background 2 小时/8 小时完成窗口分别为 ×0.7/×0.6。本次仅增加已有同步计费路径的默认价卡，不新增 Batch 接入或按 Background 完成窗口结算的能力，也不把现有 `flex` 档位当成这两种协议已获支持的证据。

没有数据库迁移或历史账单重算。源码合并不表示生产配置已经更新；部署后才生效，回退旧二进制会恢复缺少 6.3 兜底价卡的行为。

回归用例位于 `backend/internal/service/openai_gpt63_pricing_test.go`，覆盖内置/空远端/旧远端/打包目录、统一 resolver 与旧计费入口、272K 边界、混合缓存 TTL、Fast、显式覆盖和未公布型号隔离。运行结果以对应 PR 当前 head 的 CI 为准。
