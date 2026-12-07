# MiMo、Doubao、Hunyuan

平台名称在所有语言中固定使用英文品牌名；ID 分别为 `mimo`、`doubao`、`hunyuan`。账号、分组、调度、用量归属均保留独立 ID，复用现有 OpenAI 兼容网关。

| 平台 | 默认 base URL | 鉴权 |
| --- | --- | --- |
| MiMo | `https://api.xiaomimimo.com/v1` | Bearer API Key |
| Doubao | `https://ark.cn-beijing.volces.com/api/v3` | Bearer API Key |
| Hunyuan | `https://api.hunyuan.cloud.tencent.com/v1` | Bearer API Key |

本实现只登记 Chat Completions 上游端点。Responses / Messages 入站使用现有协议转换，不代表供应商提供这些原生端点。不提供 OAuth、Coding Plan、余额探测或新增多模态能力；未进行真实上游推理验收。

官方资料（2026-12-07 核对）：[MiMo API 与认证](https://mimo.mi.com/docs/en-US/quick-start/faq/api-integration)、[MiMo Chat](https://mimo.mi.com/docs/en-US/api/chat/openai-api-post)、[Doubao Chat](https://docs.volcengine.com/docs/ark/chat-api?lang=en)、[Hunyuan OpenAI 兼容接口](https://cloud.tencent.com/document/product/1729/111007)。

第三方 OpenAI 兼容网关可填写自己的 base URL。根地址自动使用 `/v1/chat/completions`；含 `/v1` 或 `/api/v3` 的地址保留其版本路径。模型 ID、大小写及别名映射使用账号实际目录，不内置推测的模型白名单、支持状态或价格。第三方模型 `Hy4` 应原样填写身份映射 `Hy4 → Hy4`；不能据此断言它是官方模型 ID。手动同步按账号操作，关闭模型白名单自动同步的账号继续保持关闭。使用共享 Key 时，目录同步只接受当前平台的模型前缀及该账号已显式配置的精确映射目标；未知部署 ID（如 Doubao 的 ep-* 或第三方 Hy4）须先手动配置映射，不会因同步混入其他平台模型。

已有 OpenAI 兼容账号不会自动修改平台。管理员可在“账号 → 编辑 → 平台”选择新平台，核对 base URL、模型映射、目标分组后保存。API Key（包括后台保存而前端已脱敏的值）、base URL、显式模型映射/模式、关闭自动同步策略及通用成本/额度设置保留；旧平台协议与能力观测丢弃，不兼容分组解除。OAuth/带影子依赖的账号仍遵守既有迁移限制。账号名称和分组名称不翻译。

没有数据库结构迁移，也不会修改生产账号。回滚到不识别这些 ID 的旧二进制前，需先停止使用新平台，显式迁回兼容平台并核对分组；不能直接假定旧版本可调度新 ID。价格按既有账号/分组模型价卡配置，本次不添加未经核实的供应商价表。

新增提示 ID：`native-mimo-doubao-hunyuan-platforms-v1`，展示于账号创建/编辑及分组创建/编辑。共用现有当前浏览器、当前管理员的关闭状态。
