# 上游 v0.2.27 完整同步记录

2026-12-02 核对 GitHub 最新正式 Release，目标 v0.2.27（2026-12-02 08:35:24 UTC 发布）。上游范围 9494105c7e350937a61bd78b3f913a5a10867f58..4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5，对应 v0.2.26 → v0.2.27。production 基线 d6d99d04ded59b89df6505169090dc4d870b879d，fork 版本 2.26.1，上一同步 PR #1096。merge base efe9aab1e4ec89a42ba45e8dac20e882c5409a6a。

46 条非 merge 按 first-parent 接纳顺序完整引入，全部保留来源 trailer。40 条 merge 已检查 remerge-diff，不重复重放。范围内 git cherry 未给出完整补丁等价项；x/image v0.45.0 已在 fork 生效，冲突核对后保留空来源提交。

## merge 独有整合

- b20c5d0e78e3cf23d4a1a77c79babebbdb1fc196：保留通用 agent namespace 探测，移植到 fork 的共享 apicompat 来源校验路径。
- aa25d20690305236354ee5eaddc4b86b91b3e0a5：同时保留 clean cache / singleflight 与 Stop / worker 等待字段；懒加载空队列同时监听停止信号。
- 其余 38 条 remerge-diff 为空。

## fork 适配

- VERSION 和赞助提交先引入，再独立 fix 恢复 fork 2.26.1 与 README；NiuProxy 资源在基线已经不存在。owner 更新地址和发布通知 opt-in 保留；采用发布前 VERSION 校验。
- Codex 上下文保留原始输入身份/次数匹配、tool_call_id 检查与非原生出口转换。WS string input 只转换发送副本，292、RPM、请求已发出保护、会话鉴权与交付计费保留。
- HTTP bridge 增加连接 64 MiB / 进程 512 MiB 回放上限，保留已交付输出和权威终态。Redis 增量写入保留 Redis 6.0 GETSET 降级；模型诊断保留分组/API Key 权限。
- 风控排除账户与 upstream scope、关键词/API 豁免、恢复上下文隐私并存。缓存摘要补入分类开关、每 Key 地址与凭据集合；共享结果 EngineMeta 在请求内复制。
- 用量保留日期区间、API 指南、取消行为和观察者模式；图片导出数值化。账号导入保留 Qwen 等 fork 设置。
- DeepSeek 首事件标准化实现、调用点、回归保留；源码审查不代表线上验收。

## 管理员提示

- moderation-excluded-accounts-20261202：风控账户选择器。
- codex-hidden-auto-modes-20261202：分组 Codex 目录开关。
- account-scheduling-thresholds-20261202：创建/编辑账号阈值。
- 已补公共 NewFeatureBadge A→B→C、同 ID 多入口、持久隐藏回归，结果由 PR CI 记录。

## 验证边界

已完成 git diff --check、来源 trailer/merge 差异和接口调用核对。按仓库约定未运行本地全量测试、lint、类型检查或构建，交给 PR CI。UI 截图待补。真实供应商、生产、发版、部署未执行。最终检查与合并状态以 PR 当前 head 为准。

## 来源映射

| 上游 SHA | fork SHA | 状态 | 主题 |
| --- | --- | --- | --- |
| f53641e53c8da5efd959595c1eac696bdc0a3a57 | f9304e57dce6b4123f83320dbf984e6eddd86b95 | 已引入／必要冲突适配 | chore: sync VERSION to 0.2.26 [skip ci] |
| bc1a71708343184213c8a8ffb493296be0200966 | 034db855f7da0c5daae886c1847e12b897ff0b7f | 已引入／必要冲突适配 | fix(openai): normalize standalone browser tabs context |
| 638b48c876fd2c54ec24b06f86ed63a7e85221bc | 3646b12caf431fd9784c3e42a25c1bd9b9b66e66 | 已引入／必要冲突适配 | fix(codex): normalize agent context outputs without call_id |
| f84d1d3eb2e2cc26ec10d88b5e911d3fc504c715 | 9e55751ed3d69a70dc3de59e1764b913fc9657ee | 已引入／必要冲突适配 | fix(codex): keep browser_tabs tag and name unknown agent context |
| 50eb7befece23a391fde2547bec24bd2a40e423e | 2ece581e005ddadd00cd3af8d88615792b695dfb | 已引入／必要冲突适配 | fix(scheduler): preserve resolved Grok subscription_tier in metadata projection |
| 80ba2fca9a9095efb1f998c0694b9f08a714f511 | 2e0f097ff5c2a89bc20621935957f8f28cb43df4 | 已引入／必要冲突适配 | fix(websearch): authenticate Tavily with a Bearer header |
| 1e8f5f3c393580e8df2eac6f2b3d9f80549ee46f | 9db8bf437069200170895231c590edefc54dc035 | 已引入／必要冲突适配 | fix(websearch): show why the admin web search test failed |
| e40a84edacbb10ad9eebe09ff40863aee29db33f | 7bb7216691aa4c43aa0ee29f0132e68dbef6dcca | 已引入／必要冲突适配 | fix(apicompat): keep max_tokens above the Responses thinking budget |
| cd73d7975e1f672dafc46525620e974edcc4a01d | 498328c6dc530969a6c77aca435bd593028c336b | 已引入／必要冲突适配 | fix(accounts): preserve Antigravity options on refresh token import |
| ef3649aafe8b7caf293621f0dae366d3a82b34fc | 88b458def1771cf4bb7fd16a78f04cd03e2df70a | 已引入／必要冲突适配 | fix(frontend): keep usage displays tied to the current request |
| 527c37ac26cf553c27a398327d90800c96641292 | 6c6c9a436637a269be45393876861132d30ab21d | 已引入／必要冲突适配 | fix(channels): include mapped Gemini models in Antigravity pricing sync |
| b089e60895f028dc6d3ec1330c994f8a25f8e37f | c799ff8b777c19afd11e29ee5a91b07e627769b2 | 已引入／必要冲突适配 | fix(gemini): send only Vertex Schema fields in tool parameters |
| 5620cd6bacd216dada8861d94dd8bd38aefc0703 | c96e8144db6d787bd443e786e8c18d5c82912e7c | 已引入／必要冲突适配 | fix(frontend): drop Codex config keys removed upstream |
| 0e35d49c99f76fe4b594ef0e0ee19292187a1203 | 0cf575ad7283d81404d28a1794e418e76698307a | 已引入／必要冲突适配 | fix(openai): convert string input to a message list on Codex WS upstream |
| 7e563855f07def0edf8eb64bcce7b7eb399ef5fc | ee41507d9f710f0dda401be9b10f5f99871fae64 | 已引入／必要冲突适配 | test(openai): check type assertions in WS string input tests |
| 2c09c5cc29daef690c0065e50de1edb0b721ac90 | f49c6a87d0c41a0c6f8dc4490255c72a6529b282 | 已引入／必要冲突适配 | fix(usage): export numeric image cost breakdowns in admin Excel |
| 8a1ca956fd52e086e132345242957b9df3ef6fc8 | 11b2ef7f1bf8988536a2b8eadb7993d3935603ff | 已引入／必要冲突适配 | fix(antigravity): keep mid-conversation system messages in place so the prompt prefix stays cacheable |
| e141954afcdbc8279b3024891846cdf8ba8dd07d | ce9db374999e7ea199c450f9788bec7ab9499c09 | 已引入／必要冲突适配 | fix(billing): update Gemini 4 Argon and Carbon to regular pricing |
| 854b16dfe80b8093733c2263acea610120dc200f | d029ec498ce7aace7f791f8f0e249cab12baa633 | 已引入／必要冲突适配 | fix(content-moderation): add Stop so background workers can be shut down |
| ed3317d02bb277022b93cfb1ebae515eaa09a552 | 6dcfb3bb9527751e7cb0c14b320c6600ee0df966 | 已引入／必要冲突适配 | feat(openai): let API-key accounts send an isolated session ID on Chat Completions |
| c15bfc71cf1f26d7269f48fe024d1a623a4fb3a0 | ca9314349c2719a91d862d73a8bdbfbbf30ead48 | 已引入／必要冲突适配 | perf(scheduler): skip rewriting unchanged accounts in scheduler cache |
| cbde784ed0d20fc796e410745963a5f0c88898ee | 1c8e4462f8846484a95523f2f45356fe55a6a0e2 | 已引入／必要冲突适配 | fix(gateway): retry OpenAI upstream once after a pre-output connection reset |
| 79f84cb2aa64c2362226985250241acb56207dcd | c1a12fe7ec77edc9319ea5c037c38ee23cb5909a | 已引入／必要冲突适配 | feat(groups): add switch to keep upstream-hidden Codex automatic modes |
| 799aee99fd7a77585c0a3d82d391081904d55bde | 003d78b6bd00680bf0c69d42b114235ea46afa50 | 等价依赖，保留空来源 | fix(deps): update golang.org/x/image to v0.45.0 |
| 9f6e0f76ba294b7d0f5c4c839943933f89affc59 | 2235d035cfde66087df2424d70b583c2e2e8fd67 | 已引入／必要冲突适配 | fix(deploy): pass Antigravity endpoint and 429 cooldown env through Compose |
| 7613baf97c310ca676af5e06c62cf11e33720232 | 27103ffeeeaad2497c7d356bd3b8b9b9d5e4bf60 | 已引入／必要冲突适配 | fix(openai): spend the earliest-expiring reset credit on manual reset |
| f34df0e313b1a5e3ae8a929aaeca237c9062ee21 | f5c22379ce4e2267baa97588e4addf6122c56139 | 已引入／必要冲突适配 | feat(accounts): 让所有受支持平台都能配置账号级自动停调阈值 |
| 0dba88681bd983a64913e2452545743194d28f34 | 1dcd66eb42d32a9ba92112d0de2203fd9751358d | 已引入／必要冲突适配 | fix: hide create-account scheduling threshold unless submit writes it and reset it on close（audit follow-up for #9135） |
| df3c428142fcf6874dbafe2e9ec7d91aea3fac9c | 72fa0cecb20822aaf7afbe442291a34538990ec3 | 已引入／必要冲突适配 | fix(openai): fail over standalone alpha search on API-key upstream 400 |
| 71436d44cc67104522b90a5e079a74e16167321b | 51eb17d7f06896900bd58bf746a07733f4c48590 | 已引入／必要冲突适配 | fix: keep existing 400 classification before alpha search API-key failover（audit follow-up for #9149） |
| e7f32da0a80d721bd631d7a9c6f8dbebac7ef41a | 7bf6be0be91dc52e5c847fa1814b7d5641ce57b1 | 已引入／必要冲突适配 | fix(gateway): return Retry-After on rate-limit and pool-cooldown errors |
| 8aa5c2a4ba3627072f4b866d4dcabfa2d1588f2e | 5b82cd31d1a9ba79e939e2e3e489cc5219143a34 | 已引入／必要冲突适配 | fix: omit Retry-After hint when any supporting account is not in persisted cooldown（audit follow-up for #9197） |
| 56e27df2d7c7f48406da3f62e8ab9d4ccfbb72fd | 8366510ca8c4d2fd1ba8920f50b4ba6b2c4bccbc | 已引入／必要冲突适配 | fix(openai): keep Codex catalog ETag in sync with codex.response.metadata |
| 385e07ca8568890aa5d27caa8558de62a8b8c59d | 20207eb46e776958a71af6fa6073a3edc370c2bb | 已引入／必要冲突适配 | fix: shorten Codex models ETag mapping TTL and clear it for upstream-less manifests（audit follow-up for #9199） |
| c5b12503bbd3991a853c40815102a3b42687eb01 | 284ae4f8077328934e0f3610bd8531f3339b0459 | 已引入／必要冲突适配 | fix(openai): bound WebSocket HTTP bridge replay history |
| 9e63d8b986d58e0d451c243b4c5a5e43572053cc | 4a1acbff1162e5c7b1b99b13c0d946d6704c4a40 | 已引入／必要冲突适配 | fix: 非续接未缓存轮保留 failover 输入并去重共享历史字节（audit follow-up for #9203） |
| 293428484457b93727a6d3a0eb00a0156979973b | 544ccf472f46d78cb61c6103d8d8f2c9232bdad1 | 已引入／必要冲突适配 | fix: drop bridge history when end-of-turn resize does not fit（audit follow-up for #9203） |
| a622eca4f935329962ec85d1f240abbee58299e7 | 1a5438d284efcaf7e7ba95a1d7ba7b3bf840edf6 | 已引入／必要冲突适配 | fix(openai): strip safety review details from client-visible failed events |
| d6f167622dd707bd4c4427ac2541b94e2d06652c | 1784ce76a73e5c9345e50795470e901cd9c2c2c5 | 已引入／必要冲突适配 | fix: 在 WS ingress/桥接/passthrough/HTTP+WS上游路径剥离安全审查详情（audit follow-up for #9147） |
| 1a55e8297368ed704c018bc4c05aa441836de871 | f70b14ff6c85fb4aeb642047ec8e8610db3241e1 | 已引入／必要冲突适配 | fix: strip safety review details using the resolved SSE event type（audit follow-up for #9147） |
| a64db2860beb39d9dd4187a6a51fa19dc9ccf287 | 1c19a93f715f848d03bfb5806a8a15f37eeae569 | 已引入／必要冲突适配 | test: pass the replay collector argument added by #9203（audit follow-up for #9147） |
| ec0e489ab770ea188ef221bd0abf6c8e0e3efb46 | d86e3d36ff94d34b7774c9fbf25ea55e60ffb73a | 已引入／必要冲突适配 | fix(release): require the tagged commit to carry the release VERSION |
| bf88f07f4645a7f955a90105ebbd360ce8c1fe32 | 9b6e62ec2f073825e8f8fc7565d69c9f48eef845 | 已引入／必要冲突适配 | feat(risk-control): 内容审计新增排除账户豁免机制并优化同步前置拦截性能 |
| 24b70236d5354172444194487d91e8ef61ab25cf | 5341dadb71c0bdf4a7b91444baefbba25f862f16 | 已引入／必要冲突适配 | fix(risk-control): audit follow-up for #9191 |
| ce7940a9007f77cd38294c4608d425b72bb6adda | 2b0626e895ae0d63defef4a216663bee2ad0247f | 已引入／必要冲突适配 | chore: update sponsors |
| 4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5 | d100ec9b3b6a54e9beeba08968df207a777bb151 | 已引入／必要冲突适配 | chore: release v0.2.27 |

## 后续依赖补齐

- 40d9c0964b05f192f3b31ab155aa037eebf42593：HTTP bridge 指纹初始化。v0.2.27 新测试依赖该历史实现，production 原先缺失；以 -x 来源提交补入，随后独立 fix 保留 harvest 身份优先级。46 条版本范围来源之外另计 1 条前置依赖。
- 40 MiB 回放测试保留原输入规模、两轮网络请求及预算断言；race 模式下允许 2 分钟完成 fork 校验扫描。
- transport reset 额外重试不能借用 400/409 可读历史恢复的单次预算；原断连用例继续要求生产请求数不增加。

## 全量 CI 后续适配

- 旧版 RED 仅补 sourceETags 存储字段；恢复状态判断留在当前 Forward 调用点，避免纯 transport helper 依赖旧版不存在的恢复实现。
- 保留 DeepSeek、本地 BPS 拒绝与 request-scoped capacity 的安全 Retry-After；一般上游 429 使用新增 300 秒上限。
- 测试 fixtures 补齐真实分组归属、fork 既有身份请求头、手动额度重置前的到期顺序查询；Gemini Argon 断言同步正式价格。
- 原生 ctx-pool 的字符串 input 断言按列表表示检查相同内容，passthrough 保持原字符串；原始数组历史的断言不变。取消请求在 fork 准入前停止，不产生上游提交。
- one-shot body 测试直接传递不可重建的原请求给 retry gate，并保留可重建请求的阳性对照；不再通过修改发送层克隆请求的 GetBody 模拟原始请求。
- 前端配置检查区分 TOML 顶层与 sandbox_workspace_write 节，管理能力与 Pinia fixtures 补齐；停调阈值和生成配置共 40 项定向测试通过。
- Redis 真实集成回归发现相同载荷跳写会留下旧 TTL，且 MGET 将错误类型与缺失值都表示为 nil。相同载荷以 PERSIST 恢复无过期语义、不重写内容或推进修订号；变化的元数据继续使用 Redis 6.0 兼容 GETSET，保留 WRONGTYPE、旧快照不激活及失败后的全局失效。原集成断言不变，新增对应单测；调度缓存单测与三个真实 Redis 集成用例已定向通过，最终全量 CI 以 PR 记录为准。
