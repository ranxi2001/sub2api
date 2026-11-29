# 上游 v0.2.26 完整同步记录

固定生产基线 `a5682336513fd5d2ea7a93c4ad18d5c9e85fb2f0`（fork 版本 2.25.6），上游范围 `348997267d756eab5729bb6b78a275a15d18796a..9494105c7e350937a61bd78b3f913a5a10867f58`，对应 v0.2.25 → v0.2.26。2026-11-29 通过 GitHub Release 元数据、fetch 和本地对象核对。

范围共 152 条提交：78 条非 merge 全部保留来源 trailer，74 条 merge 不重复重放。按上游 first-parent 接纳顺序重放各分支的实际提交。两条已等价的工具链/分配测试提交保留空记录。另补 7 条 MCP 前置提交及下列局部依赖。未发布 Release、未部署。

## 冲突与兼容

- 恢复 fork VERSION 2.25.6；owner 更新地址及 CI 工作流保留。未修改赞助内容，因为本区间没有对应变更。
- 保留 292 ticket、OAuth 绑定/请求已发送保护、Mistral/Qwen、账单收据、观察者视图和原全局模型展示设置。渠道 response_model 使用独立、默认关闭的渠道开关。
- DeepSeek 首事件标准化的实现、调用点与既有回归保留；Chat length 以 response.incomplete 收尾，但 fork 的 reasoning-only 响应仍以 response.failed 终止，不把思考内容冒充正文。
- 工具名分片恢复接入 fork 既有 SSE parser、终态检查及取消路径，保留用量观察次数和终态延迟写出。上游工具名测试保留。
- 手机用量详情沿用可滚动对话框，桌面采用既有测量与边界限制；对应上游手机 tooltip 测试适配为实际对话框交互，既有桌面边界测试保留。
- MCP 默认未配置 MCP_PUBLIC_URL 时关闭，补齐授权、撤销、审计、IPv6 限流和 SDK 安全修复。新增 `249_mcp_oauth.sql`；回退二进制不删除 OAuth 表或撤销授权记录。
- 新增管理员通知：渠道实际模型、账号错误统计、代理出口、用户名列、MCP、图片安全记录；同 ID 多入口共用关闭状态，公共通知回归参数表补齐，测试由 CI 执行。

## 历史依赖

- `01a1a78db2c3ce88565d924c0804a40062472221`：Antigravity 身份文本中性化。
- `835803a7021c3255c6f19019329de923085f5f47`：Responses 转 Anthropic 前保护 task-bearing identity preambles。
- 以上两个依赖的相关实现与回归随 `2b836b7b7` 冲突整合进入；未声称它们原先在 production 完整存在。
- `f654c23eb7af2da100c3c23c7a4e58afa2ee6400`：thinking filter 无解码预检查，作为 `20a6b86a4` 测试的实现依赖补入。
- `489cfd5f4f7893ac12d3bb93a38d9f1baea7171f`：网络冷却可关闭配置的字段、默认值及 Compose 透传按 v0.2.26 实现补齐，默认 false；不清理既有冷却或管理员暂停。

## 非 merge 与依赖提交映射

| 上游 SHA | fork SHA | 状态 | 主题 |
| --- | --- | --- | --- |
| `0f6671457132425d1b84f3d80536b53e02942424` | `66ac7e73037f0a837b87301c04b94f1501c536ba` | 已引入／冲突适配 | chore: sync VERSION to 0.2.25 [skip ci] |
| `5f12044f59d6cc317f9bf64861fc023c02620434` | `f59386847d81334e2a4786caa60b2ddb8d6354e3` | 已引入／冲突适配 | fix(accounts): refetch Claude and Gemini usage cells when auto-refresh updates a row |
| `cc2a2616d84d2d685818a37e784a381474f2e5dc` | `9ed4fa5fd875e3bb2a327650197459790d79bfff` | 已引入／冲突适配 | fix(accounts): refetch Gemini usage when the account's quota tier changes |
| `88b1924bd9711a458c5e78deb45c0178725e0810` | `61e7d35aadd32d2e4981e99aa8bb80ea44014f1e` | 已引入／冲突适配 | fix(openai): normalize standalone terminal context |
| `bb110fda5307a6cefa2718b72627a3623ed23546` | `1abd6bdb67759927ecfeb030519b26652418260f` | 已引入／冲突适配 | fix(ops): show requester in request error details |
| `c3219a14ed48c5a8cf2c53f3a346686f77110721` | `c5a517e28b821c4decb17a26fcd40926fbe8f378` | 已引入／冲突适配 | fix(gateway): do not overwrite a sticky rebind after a long forward |
| `30fe563b1fc97fb73891abdc81f8403b8b339ebe` | `039329a8a331e1554957165596540918c68c9a8d` | 已引入／冲突适配 | fix(gateway): restore tool names split across stream deltas |
| `33ce4ae91484946c1db425349c970a627d8534d2` | `82161fe9138e687d38ade41ad18fcd9498aef68b` | 已引入／冲突适配 | fix(openai): recover sooner after transport reachability failures |
| `f3a0a652451d4ce395e98f5ad3cd7732ef80a29b` | `9e29f159f22f4015ef0577bbf413c68e4b24edf3` | 已引入／冲突适配 | fix(ratelimit): 智谱平台过载 429 改用秒级冷却 |
| `52b5d71d607327edff2a9d46566c9519182615e0` | `dd358d5ae177eee2a3ca9150f3a59b8db6c2dd9b` | 已引入／冲突适配 | fix(gemini): preserve stream usage after empty metadata |
| `8decae97790c4875b07e940819233878262688a7` | `f60c9eccb421ea02964b82b41e74328a52a8d4cd` | 已引入／冲突适配 | feat(accounts): show upstream error counts in today stats and usage trend |
| `0c7d3ff58c64075aed0cb2f819a4e47d80bca7be` | `ef1ee58a06b88b16212841794c021aedcdf94fc9` | 已引入／冲突适配 | fix(accounts): show proxy account counts in account dialogs |
| `876f137d8fbfa1dd873fd31831d18f10241dc3eb` | `f15eb2beb7828d8231d2a8a4b24f771f2d25abaa` | 已引入／冲突适配 | feat(antigravity): let upstream choose Gemini stream summaries |
| `2b836b7b7c26c8f14ccd26d10c2a8404830bb640` | `ec85822cf6f70219a815ade407f95861e97a5595` | 已引入／冲突适配 | fix(antigravity): handle versionless system identity openers |
| `fe72ddf1ae7e027958ca0724f48fbcf64e037987` | `4287a315d04c20a82c385676d82e61713f2d6709` | 已引入／冲突适配 | fix(moderation): allocate async moderation queue on demand |
| `1f5ca63440be22303352787c45e08fedf7982f98` | `dc0bcd47fd447044a6a391bd7afe0634525871af` | 已引入／冲突适配 | fix(openai): account SSE keepalive bytes across failover attempts |
| `f90198a5ee971af481c0a68534158b938d56fc42` | `15e4426de145bb30df0172b8f5ad5ac7f9985856` | 已引入／冲突适配 | fix(codex): include Command Code image capabilities in model catalogs |
| `b3fdd01f0bea95e2b9ce22dcffabec41dacb85be` | `a201c94680f64981b36527afb5d0e66c964325eb` | 已引入／冲突适配 | fix(opencode): 上游 User-Agent 版本更新至 1.19.6 并支持环境变量覆盖 |
| `afd87f38be65d5bbd37e6a94ed744952772cd31c` | `c657a5930d3c228665b8ea0a07060605cc4bcbd9` | 已引入／冲突适配 | fix(frontend): keep help tooltips aligned after scrolling |
| `1ba1ae8ef026f80a9282d9f2f7ea8098207f540a` | `c8de22c6b44e96f79a4416af702335552e7a4504` | 已引入／冲突适配 | feat(proxy): show exit IP and last check time in proxy list |
| `21a95dbaa870aaa7dce1e2a461af5996b6a78e99` | `15c5ca0f7defdfdb9c8f9a051ce47af2e322ddd3` | 已引入／冲突适配 | feat(openai): let API-key accounts opt into reasoning_content on raw Chat Completions |
| `2945ecf89b831f2f4dfcc458f36d7226abe601bc` | `bd8905c64731e22c6df02b84028164dae383b474` | 已引入／冲突适配 | fix(openai): default DeepSeek effort to high in the Anthropic bridge |
| `a1c7be6e907f1c932cb6e966d4692395ea89ebc5` | `6a170f86b77aff5d0d821a97c74489b742225e29` | 已引入／冲突适配 | feat(channel): optionally show actual response model to users |
| `8c4336eb581a330cea2a03aaf825deb915aab365` | `a0d4c5d51ad6e6c57761101e90def6f5c18786c2` | 已引入／冲突适配 | fix(usage): chain Localized on user usage DTO mapping line |
| `5c95c63e15e2ace07baaa60867f72edf5abee49a` | `d56263eb691df7fd6613c7d15eded79710fc8623` | 已引入／冲突适配 | feat(codex): let accounts declare image-input models |
| `08970a804b1a64c6f90141c456ebecff385170cc` | `3621823cc635a0bcfabfb32d2379fc571bff0909` | 已引入／冲突适配 | test: reproduce stale Antigravity cooldown after final retry |
| `5f9c4d0135e03cea65661095dea795a61d0d748c` | `dbba7d3e003d02da5a888a6ba7b1482a60833f3c` | 已引入／冲突适配 | fix(antigravity): honor final retry reset when cooling models |
| `bff0f1554fb2d6f31f736bf8dc6e2bf4bfba2b95` | `ca0c622ec8b12b9516e1a49654ccaa523b37a5bc` | 已引入／冲突适配 | fix(antigravity): skip SSE comment keepalives for js-genai < 1.32 (Gemini CLI) |
| `20a6b86a4a66ca3408dfd7fd0e4a8bbe9c01052c` | `35ea868897249a841777025d6a33de4dedefa5c9` | 已引入／冲突适配 | test(gateway): measure signed-history allocations in a child process |
| `3b6095912cdf2391fa81c275dd872cc80832b694` | `426072361c0f1dc2bdf6817d752902f6738339ca` | 已引入／冲突适配 | fix(frontend): theme the MCP consent dropdowns with the common Select |
| `fc2471c2d52af464b3bb0ea4dd5eb1678a5b2029` | `7202530b66241a4b0cf1047e1ae25f04e7f20d11` | 已引入／冲突适配 | feat(usage): add toggleable username column to admin usage table and export |
| `6637b280aab04d97c7c6572f17d79d81d10e7d31` | `8af7b983b944a274bb1f6cc2f7290756d1dced8f` | 已引入／冲突适配 | fix(gateway): report Anthropic thinking_tokens as reasoning_tokens |
| `b5e9549c547817b3af4ace1acd64b660e0231a6c` | `cc95e05cbe88af496f9fb57a0296601ca83a420e` | 已引入／冲突适配 | fix(antigravity): honor group mcp_xml_inject in Claude transform options |
| `c5622ce6cfa7e666a0400803de9a5105e8f32145` | `fea73c70b28b4e57b747328290dc738c668e0837` | 已引入／冲突适配 | feat(openai): 同步 Codex v0.172.0 内置基础提示词并补齐 5.6/6.0 模板 |
| `75e6df8f4a6e0b931f6ac6c55d3e3de03abbd2f3` | `310fbf90e40fb896dc2278b3b1dcf31cf7db931d` | 已引入／冲突适配 | fix(risk-control): record image safety-system rejections in the risk center |
| `397f66aebf80a0dd144cd12a3785f91378fd1b53` | `14ae5aa4726faf7a4764f0d7601657d1123f7886` | 已引入／冲突适配 | fix(risk-control): tighten image safety detection and display |
| `fd2f9770a225811b1e0cfe1ab47de604a9c85695` | `0564096401c0e3a5104750edc11a0c46524ae63e` | 已引入／冲突适配 | fix(accounts): show proxy account counts on the right and keep them fresh |
| `2ad419706d4cd52bd34b6afd928722cc9feac32e` | `5b54e3f89cfb301b51f2940c152d98c603c2c3f6` | 已引入／冲突适配 | fix(accounts): keep older proxy counts when a newer refresh fails |
| `8ea6cd527ff8278b935020b5b13a5b12231c5997` | `ec74094d40d2fd0d9910ada49ce7298801aa6c74` | 已引入／冲突适配 | fix(update): require checksum verification before installing update |
| `126d7743e2a34de764593d60560af9474ebfd1f6` | `5dcf6cc43a6481b31411679a1a05217539465a29` | 已引入／冲突适配 | fix(responses): include requested model in compact failure events |
| `e8d71b932ea515f122fbd492ee429048b42231c1` | `f539b83ae6f6b5a0c0df4f00d3f8b2d7c6b82f34` | 已引入／冲突适配 | fix(accounts): show local Antigravity usage statistics |
| `3d23cc9958e7a0e440351beb4783adf625c95bdf` | `b222e711d0558f9df3a50f1128b4fa36c93a9e4a` | 已引入／冲突适配 | fix(antigravity): keep parallel tool results before media |
| `5c69ca4c26a45f96d49e92fa50aec9d3476b75c6` | `c7605f1762359419360d4fef37bb1b9c2ccf6d51` | 空提交，等价行为已覆盖 | build: use Go 1.27.4 to address standard library security finding |
| `0cceee50e07ba45c24c7e8f62503796df3ff76c2` | `a6d6e1be6d6f149df87f65fbf015504e0f715a3e` | 已引入／冲突适配 | fix(frontend): keep long quota labels clear of progress bars |
| `95efb93c7ae2708d5f58b1f197646dfe32c7f964` | `b69096ac646f73ee4b8735703e5e034b5c82df59` | 已引入／冲突适配 | fix(openai): fail over Sol tool requests on Chat-only accounts |
| `a4a9c3404ba9f32e203e025e1c75354bf7d2d046` | `65b80e2a5dd51742eb92e31778c651964cc331da` | 已引入／冲突适配 | test(openai): use input-item additional tools fixture |
| `71fa80873d7c214065344c537992954d7a680695` | `46171b919076888df4f648d87c5c526b9cfe1f38` | 已引入／冲突适配 | test(openai): assert failover through selector calls and account state |
| `c62ccd5ee038f9a1bf30558b71e8efdfac9e23a2` | `962cbf8bbf3826c67ceaccfe957420373232ad16` | 已引入／冲突适配 | test(openai): cover Terra compatibility failover |
| `38605c1fe89ac5b49b2deb159e9633a2262ef0fb` | `169b607af4bf393f347121c095d46af8fb942547` | 已引入／冲突适配 | test(openai): keep invalid Terra effort out of capability failover |
| `217925ca0b19c812c1dd69ed49da75cbecd60180` | `6100f9f353366aed8bd411afcb299e0521f381c4` | 空提交，等价行为已覆盖 | test(gateway): isolate signed-history allocation measurement |
| `1dfd0224cd513be90ef3e8f2537acdd57f5b7bda` | `79119b354a9fffbc44d8f1117157e6e7009f6cc9` | 已引入／冲突适配 | fix(apicompat): preserve Anthropic URL image sources |
| `28eb088cd663f8ba1e5726352ed46970aab96d02` | `9c1a837ce674091dda9f892649925de356e2ffa8` | 已引入／冲突适配 | fix(kimi): recognize K3.1 Pro models and enable Codex reasoning |
| `8dc297ce94b99001832e20f67d92e8950f04fb97` | `7c1e3c8cbe72e57a421c55a2b8a14621d2847fcf` | 已引入／冲突适配 | fix(kimi): add bundled K3.1 Pro reference pricing |
| `ccac47e187135392bb900010ab4b0720a878a819` | `7f282f6dfa787ce4219886868034b71ece71b5fc` | 已引入／冲突适配 | fix(kimi): expose K3.1 options and preserve explicit disabled reasoning |
| `fa375e60e1808157cecd6ae15703820330bfc85d` | `a715745087574f489e17508ce4a8f242bc899cf5` | 已引入／冲突适配 | fix(kimi): keep stripping the Codex none placeholder for K3.1 |
| `b74ed3cda478edba812ef9bfa2014b1d27a7857c` | `7e75ddbacdd300158955d2facfbe475d56fe6888` | 已引入／冲突适配 | test(grok): synchronize free-quota refresh tests |
| `27f044d45e775932c66887af84d8ca7bb84b817c` | `3293d159eb1abaaf8fd9409c0ec1bece0357b154` | 已引入／冲突适配 | test(grok): skip setup resets for private quota caches |
| `85cf1143326b8f6d4b9d3fd17b24b1b955e14de4` | `4e7282291bb5edbbf0a6dd52eb755a382682b1b7` | 已引入／冲突适配 | fix(gateway): reduce large request allocation and retention |
| `8950e12524b01955ae339cb64f52c34b1d06043e` | `ae5386585c7e107599e2ff6c571c0d8774ba6383` | 已引入／冲突适配 | fix(gateway): keep OpenCode session hints valid JSON |
| `fb9ba3f7dd3c068ae9b114b892ca9b51310e90c6` | `6f2b4309243dc5ded07f18947bbc70d0526bf1b5` | 已引入／冲突适配 | test(openai): synchronize WebSocket TTFT fixtures |
| `eb4d34c5e1a127752c9573b9b807643284ca3af7` | `16a931d922f46ae1784485c34e98ca4e2240a4bc` | 已引入／冲突适配 | test(antigravity): stabilize repeated pre-content keepalives |
| `e281ae3e88b560e57eec5d765a5838e16e22bb55` | `cb0f62d1d143e25815419898c7853b6b01d721aa` | 已引入／冲突适配 | test(oauth): make late refresh deadline deterministic |
| `650fab97d2c3340b32dc0fbf6818087db0cdaaed` | `1259ae6f44d65fb3234a93c4313cc5024b6d7cef` | 已引入／冲突适配 | fix: sample Claude usage on chat completions |
| `cbe5bfd1cba44c6a775445a1a035401f3d8ad4fd` | `92a7dc131e90289ca9bab4f79ae45d1148d71439` | 已引入／冲突适配 | fix(gateway): sample Claude usage on the Responses bridge too |
| `959d365324b57cc9e1118588fb4bd0b9cbf795c0` | `d50cd5577548a4dbcf2453072fda01ee13b07e6b` | 已引入／冲突适配 | fix(moderation): moderate Anthropic URL image sources |
| `2e8b1ad7fa294f06282903d609db5396a3336a25` | `ed0987ad14fc997f0128cd855afd2b43c6a1a828` | 已引入／冲突适配 | fix(antigravity): preserve fractional quota utilization |
| `14f949cbe2d94ddba9aab81aed611c6673e65b55` | `1dea592e9ec191bf177a8bce85660747928e471a` | 已引入／冲突适配 | test: use precise quota utilization type |
| `5d3ec1aa16378c3ab61246049801faed73bcf65c` | `3ceb6a81a84ffaab4ab6cf34c29ddd7fb0df1f31` | 已引入／冲突适配 | fix(usage): keep token/cost detail tooltips inside the viewport |
| `8cbd318de30a0b34f19853c0e0cf02e17640c2a5` | `4b0043cdabdffbebf0a71489f827f9e7d751fbf5` | 已引入／冲突适配 | fix(frontend): keep info tooltips inside the viewport on mobile |
| `a0522fae7f3a4ddd48c1f46888c6d2232e396ac7` | `1e20da04ad717715fe4cf3e4197a3ee3dbee000a` | 已引入／冲突适配 | fix(apicompat): Chat→Responses 流在 length 截断时以 response.incomplete 收尾 |
| `289791ab2b9022846a316facf990a5bf48228898` | `6ce6262b53b6bf1aedaf4e118eba1a0acfe193b3` | 已引入／冲突适配 | fix(gateway): 原生 Anthropic 流保留 message_start 已上报的 output_tokens |
| `418bcedbbd1538b504c35011f627a628758e987b` | `6b41820bb8489b27f5676fcafc78cd6156a56269` | 已引入／冲突适配 | fix(auth): 第三方首登建号表单不再按全局邮箱验证开关隐藏验证码 |
| `c2f3bcfe3f7d55a2c062b99dd5d4c7cb1c25890f` | `34f3dff9c97b7ea22dd1af2df37ff62c0962bf41` | 已引入／冲突适配 | fix(antigravity): QUOTA_EXHAUSTED 429 立即冷却并切换账号，不再同号退避重试 |
| `bb58d8103e45d7634379c1beb51c57ee160e7ded` | `b65d04bf83494d5d606617cb500d90c809299f19` | 已引入／冲突适配 | fix(apicompat): accept JSON object arguments in ResponsesInputItem |
| `63b5e11e0403915e140e590345760ddc2ee93471` | `c070b7aacac5855d3d0db26314b1a1d26d839328` | 已引入／冲突适配 | fix(apicompat): merge assistant commentary after tool calls |
| `59caf6d08b812398dcfcd302251302138b683fb5` | `e86df04e5a17325e67e9add1e367408b25591fc3` | 已引入／冲突适配 | fix(apicompat): keep index-less parallel tool calls separate |
| `efda6f6fb0f187668cb5fa9b52ff1791f2376d98` | `e637087215f0bcdcfa945a716e43f1a43ae69252` | 已引入／冲突适配 | fix(openai): add Gemini thought signatures to AI Studio tool-call history |
| `9494105c7e350937a61bd78b3f913a5a10867f58` | `f49e680b689e637ddfc6cd38d386b6735710ad46` | 已引入／冲突适配 | Revert "Merge pull request #7672 from william-drakemond/fix/updater-require-checksum" |
| `f17918ea1746df840ef766ba43e019629bf7708e` | `b300671a863f6357149ea796301b2878bd9b86ce` | 已引入／冲突适配 | feat(backend): add OAuth-authenticated management MCP |
| `cf330063361b265c932b0b11cab2c59323687549` | `c6b4a3ba243bf7c132b177a309d32f8d0f02cfe2` | 已引入／冲突适配 | feat(frontend): add MCP OAuth consent and connections |
| `ee71c7f379d56d8b28595beb032883acac8c438d` | `e38ee2f7553cef26cdbefd181f2e441b61927e82` | 已引入／冲突适配 | fix(backend): harden management MCP per review |
| `8a34f1ecf30bbcd60a7243e8bbbf3050c07eba7b` | `42a4ec8d6f39fb08d180314a336419bd1af8a05d` | 已引入／冲突适配 | fix(frontend): use the MCP logo and hide MCP when disabled |
| `575dd9bc2b10825f27ddf2826cd4643df75aba20` | `f5075d8311380801949b4a995a2e985a1b88d19d` | 已引入／冲突适配 | fix(backend): make MCP client registration stateless |
| `b3eb7194c29e82ae3738fec14eaec4164d6806cd` | `a17a30cdbca0090c41c5335c0a2a3973f4ca1ed8` | 已引入／冲突适配 | fix(frontend): truncate long MCP client IDs |
| `fb22c92126b4d4877ce67caf39eb40cb88501b12` | `9793134a7396864dde946538ccee7af632e5f877` | 已引入／冲突适配 | fix(backend): bump MCP go-sdk to v1.4.1 for GO-2026-4770/4773 |

## merge 检查

74 条全部检查 remerge-diff，其中 64 条为空。以下 10 条存在整合差异，已在相关源码冲突处理中合并；分配测试采用上游最终选择，保留空来源提交。

- `fa8c944053159221d0abc61a8d9eb893fd3b7cac`：Merge upstream main and preserve precise quota display
- `1cd583d501f3cdf490d04084e49addb98a0ea062`：Merge remote-tracking branch 'origin/main' into codex/antigravity-quota-precision
- `53fa92d0a6722f699302d0bb3ac0a8ffb4a7b34f`：Merge remote-tracking branch 'origin/main' into upstream/account-usage-auto-refresh
- `06e7a2ed4bd045da457a349638f7e6801ac73ad5`：Merge branch 'main' into feat/declare-image-input-models
- `e7354a91a13032fec45846cc0e1268346b378da6`：Merge remote-tracking branch 'origin/main' into codex/antigravity-local-usage-stats
- `e6698f1ee09b472540061ae516881d466c3f1a29`：Merge upstream main and retain interleaved tool-result notice fix
- `abe5903a1749c479a4b7eaa120f0719733ee7d26`：Merge main and use the upstream allocation test isolation
- `a0c827e97bf2fec80727773200e9803a3a02db84`：Merge upstream main and retain Kimi and Terra pricing
- `3313acad75f5de4cf9106596e1798939216cae3f`：Merge upstream main and keep K3.1 Pro support
- `cd65afc0fde849d7eced7928e4f897587effc8c4`：merge current upstream main into quota precision fix

## 验证状态

已完成来源清单、语法格式与 git diff --check。初次 CI 后按编译/前端失败进行本机定向复现：service 的心跳交接、Gemini 空用量及传输错误；handler/admin/server 的 usage、MCP 与图片安全路径通过。前端 6 个相关文件共 168 项测试通过（分两轮，其中 MCP mock 首轮失败后修复）；类型检查结果仍以最终 head CI 为准。完整 CI 与 UI 证据尚待完成，真实供应商与生产未验证。

历史 RED 的旧生产文件缺少新 API，因此在现有严格历史树校验下将独立导入测试恢复至对应旧基线；当前 GREEN 与主 CI 保留全部新测试。质量目录仅补两个新增常量声明，签名数字 oracle 保留原始生产文件与原始数值失败断言。


后续 CI 整合修复：按需审核队列与 fork 空闲 worker 协同，使用锁读取队列并等待首次入队唤醒；race 回归通过。message_start 忽略负输出计数，保留已有非负用量；上游流式 fixture 补齐终态和显式零用量，不放宽生产完整性校验。代理显式重试继续合并并发点击，打开新弹窗仍刷新账号数；相关 62 项前端用例和 MCP 路由回归通过。历史计费和目录 RED 仅补新增声明，原业务失败断言保留。


并行维护更新：远端原 PR 追加 `5323212ade2243df166f045a288f6fbddb2b5a85` / `4c9db11e1d4557230411a27ea747c9878a911d15`，修复 MCP 授权与用户停用/恢复/撤销的并发边界，新增 `403_mcp_oauth_lifecycle_fence.sql` 和真实 PostgreSQL barrier 回归。本地普通 merge 保留这些提交；production 已前进至 `d77c6b5f9ed52cbf5da9521bdaddbe98f2e5490a`（PR #1097），该基线也纳入本 PR。上述新增代码与原适配共同由最终 head CI 验证。
