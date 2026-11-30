# Qwen4 / Gemini 4 Neon 默认价格

默认目录及内置回退价格覆盖 `qwen4-max`、`qwen4-max-preview`、`gemini-4-neon` 和 `gemini-4-neon-cyber-permissive`。远程价格目录尚未收录时，这些模型仍有默认 Token 计费价格。本文价格核对日期为 2026-11-29。

价格单位为 **USD / 百万 Token，倍率前**。

| 模型 | 输入 | 输出（含推理） | 缓存读取 | 创建缓存 5m | 创建缓存 1h |
| --- | ---: | ---: | ---: | ---: | ---: |
| Qwen4 Max / Preview，国际区域 | 1.5 | 4.5 | 0.075 | 1.875 | 3 |
| Gemini 4 Neon / Neon Cyber，Global | 3 | 15 | 0.15 | 不适用 | 不适用 |

Qwen4 采用[阿里云国际区域美元报价](https://www.alibabacloud.com/help/en/model-studio/qwen4-max)，缓存读写金额见[官方模型价卡](https://modelstudio.console.alibabacloud.com/ap-southeast-1/model/market/detail/qwen4-max)。预览 ID 已转向正式版，默认同价；供应商常用的 `qwen4_max` 拼写按 `qwen4-max` 查价。缓存创建没有 TTL 明细时按 5m 价格计算。

Neon 采用 [Google Cloud Global 标准价格](https://cloud.google.com/model-garden/pricing)，Priority 的输入／输出／缓存读为 5.4／27／0.27。支持 low、medium、high、xhigh 和 tiered 价格别名，以及 `models/`、Vertex 资源路径前缀。思考档别名有单独目录条目时，优先使用该条目。

截至核对日，Neon 仅提供隐式缓存，不额外收取显式缓存写入或存储费；官方标注的新缓存写入价在 **2027-01-12** 才生效，本次不提前套用。同步网关目录保留 65,536 输出 Token 上限，不把长输出续传协议的百万 Token 上限当作单次同步输出能力。

已有远程目录、分组及渠道的显式价格继续优先生效。国内人民币报价、供应商采购折扣、站内账面额度与美元默认价不是同一口径；使用人民币数值计账的站点仍应保留自己的渠道覆盖价。

更新只影响后续价格解析，不自动回写历史用量或补扣余额。未知未来模型仍需单独价卡；通用缺价阻断不在本次改动范围内。
