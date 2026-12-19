# 国模默认价卡

本 fork 的国模默认价按**国内官方人民币目录的数值**计入站内账面。例如官方输入价 ¥2/百万 Token，默认卡保存 `2e-6` 账面额度/Token；不是按外汇汇率换成美元。组倍率和用户专属倍率仍由原计费链计算。

## 数据与优先级

2026-12-08 核对的 31 个精确模型 ID 保存在 [`domestic_model_pricing.json`](../backend/internal/service/domestic_model_pricing.json)，每条含官方链接、来源币种、核对日期与适用条件。该文件通过 `go:embed` 随二进制发布，供默认价格查询、模型广场和计费共同使用；没有动态价格服务时，同一快照也作为计费回退。

加载远端目录和 fallback 文件后，已收录的精确 ID 采用这份国内基准，再应用管理员 `pricing.override_file` 补丁。全局价卡目录（LiteLLM 文件、models.dev、BaseLLM 及自定义 LiteLLM 格式源）在解析来源时同样以这份基准替换已收录条目，管理员在预览中看到并确认的就是人民币数值，目录的手动价层仍可覆盖。分组、渠道的显式价格继续优先；未填字段仍会继承默认价，因此升级前应检查仅填写部分价格的自定义卡。刷新远端目录不会把已收录条目改回国际站美元价。未收录条目与显式供应商前缀条目的既有价格保留，旧的名称规范化/回退匹配规则不变。

这次不迁移、删除或改绑任何已有渠道/分组，不修改充值兑换、账号采购倍率、客户余额和历史用量。使用 `fallback_file` 固定个人售价的部署，应将已收录型号的定制字段移到更高优先级的 `override_file` 或渠道卡。回退二进制会恢复旧默认行为；显式渠道卡不会被删除。

## 已核对标准价

以下均为人民币数值/百万 Token，进入账面时按 1:1 数值保存；输入指未命中缓存的输入。`—` 表示未公布独立写入价，不将它宣称为官方免费。未实现 Batch、套餐积分或临时促销自动切换。

| 模型 | 输入 | 输出 | 缓存读取 | 写入 5m / 1h |
| --- | ---: | ---: | ---: | --- |
| DeepSeek Flash 系列 | 1 | 4 | 0.02 | — |
| DeepSeek V4 Pro / 0813 | 4.5 | 13.5 | 0.15 | — |
| GLM-5.2 / 5.3 / 5.4 | 8 | 28 | 2 | 0 / — |
| GLM-5.3-Flash | 0.8 | 2.8 | 0.23 | 0 / — |
| GLM-5.3-FlashX | 2 | 7 | 0.57 | 0 / — |
| MiniMax-M3，输入 ≤512K | 2.1 | 8.4 | 0.42 | — |
| MiniMax-M3，输入 >512K | 4.2 | 16.8 | 0.84 | — |
| MiniMax-M3.1-Flash | 1 | 4 | 0.1 | — |
| MiniMax-M4 | 5 | 20 | 0.3 | — |
| Kimi-K3 | 20 | 100 | 2 | 20 / 40 |
| Kimi-K3.1-Pro | 13 | 68 | 1.3 | 13 / 26 |
| Kimi-K3.1-Pro-Highspeed | 26 | 136 | 1.3 | 26 / 52 |
| Kimi-K2.6 | 6.5 | 27 | 1.1 | 0 / — |
| Kimi-K2.7-Code | 6.5 | 27 | 1.3 | 0 / — |
| Kimi-K2.7-Code-Highspeed | 13 | 54 | 2.6 | 0 / — |
| MiMo-V2.6-Pro | 3 | 6 | 0.025 | 0 / — |
| MiMo-V2.6-Flash | 1 | 2 | 0.02 | 0 / — |
| MiMo-V2.6-Pro-Ultraspeed | 30 | 60 | 0.25 | 0 / — |
| Hy4 / Hy4-Preview | 6 | 18 | 0.3 | — |
| Hy4-Flash | 0.5 | 2 | 0.02 | — |
| Qwen3.7-Plus，输入 ≤256K | 2 | 8 | 0.4 | 2.5 / — |
| Qwen3.7-Plus，输入 >256K | 6 | 24 | 1.2 | 7.5 / — |
| Qwen3.7-Max | 12 | 36 | 2.4 | 15 / — |
| Qwen3.8-Max | 12 | 36 | 1.5 | 15 / — |
| Qwen3.8-Flash | 0.8 | 2.7 | 0.1 | 1.25 / — |

来源与边界：

- [DeepSeek 国内价目表](https://api-docs.deepseek.com/zh-cn/quick_start/pricing/)：Flash 收录 `deepseek-flash`、`deepseek-v4.1-flash`、`deepseek-v4.1-flash-1017`、旧名 `deepseek-v4-flash` 和 `deepseek-v4-flash-vision-exp`。沿用工作日北京时间 09:00–12:00、14:00–18:00 ×2 的既有计费规则；该规则尚不识别中国法定节假日，不能声称完全复现官方节假日优惠。历史供应商 `deepseek-r1*` 等配置不作为新的官方别名导入。
- [智谱官方价目表](https://docs.bigmodel.cn/cn/guide/start/pricing)：区分 Flash 与 FlashX，缓存存储当前限时免费，未推测免费期结束后的价格。未将老型号的输入/输出双条件阶梯压成一个平面价。
- [MiniMax 国内价目表](https://platform.minimax.cn/docs/pricing/overview)：M3 包含永久五折；>512,000 输入 Token 整单升档，输出不计入阈值，缓存输入计入。Priority 为标准价 ×1.5，和长上下文倍率独立。M4、Flash 不继承 M3 的阶梯。
- [Kimi 官方定价](https://platform.kimi.com/docs/pricing/chat)及[缓存说明](https://platform.kimi.com/docs/guide/context-caching)：K3 系列区分 5m/1h 写入；需上游回执提供相应 TTL 用量才可分桶，缺明细时沿用总写入的 5m 价。K2 系列官方计划于 2026 年 12 月底下线，保留定价不表示模型可用。`kimi-k2.8` 未获原厂同名报价，未纳入。
- [小米官方价目表](https://mimo.mi.com/docs/zh-CN/price/pay-as-you-go)：采用实时 API 标准价，缓存写入当前限时免费；不套用 Token Plan 夜间积分折扣。
- [腾讯 TokenHub 官方价目表](https://cloud.tencent.com/document/product/1823/130055/)：Hy4 使用目录基价 6/18/0.3。官方到 2026-12-31 23:59:59 北京时间的临时五折不是永久基价，需要运营者按渠道单独设置折扣；本次不自动启用或续期该活动。Hy4-Flash 的临时折扣已于 11 月 30 日结束。
- 阿里云北京地域的 [Qwen3.7-Plus](https://help.aliyun.com/zh/model-studio/qwen3-7-plus)、[Qwen3.7-Max](https://help.aliyun.com/zh/model-studio/qwen3-7-max)、[Qwen3.8-Max](https://help.aliyun.com/zh/model-studio/qwen3-8-max)、[Qwen3.8-Flash](https://help.aliyun.com/zh/model-studio/qwen3-8-flash)：默认缓存读取使用隐式缓存价。Plus、3.7-Max、3.8-Max 的显式读取价格分别为 0.2（长输入 0.6）、1.2、1，需为明确采用显式缓存的渠道单独定价；统一 usage 当前没有缓存模式字段，不能将两种读价同时表达。Flash 页面明确写入价为 1.25，不按通用 125% 公式推算成 1.0。

Qwen4-Max 输入/输出 10/30 已确认，但最新[官方缓存文档](https://help.aliyun.com/zh/model-studio/context-cache)将其精确缓存价引向控制台，通用比例并非精确价承诺；本次保留现有目录与渠道，不用社区转载或估算补齐。MiniMax M2.7、供应商别名、视频/图像按次按秒价格也没有作为已核实文本默认价导入。

## 更新与验证

更新 JSON 时同步核对官方链接、地域/币种、缓存读写、TTL、阶梯边界和临时活动；不要整列乘固定汇率。现有渠道手工加价、采购折扣及客户组倍率不能写入这份基准。

回归覆盖动态目录刷新、无动态服务的回退、override 优先级、M3 512K 和 Qwen Plus 256K 边界、缓存输入参与阈值、Priority、Kimi TTL、DeepSeek 峰谷及自定义组价格。测试使用离线用量，不向供应商发送生成请求。默认价格集成需要发布并部署新二进制后生效；源码合并本身不代表已上线。
