# 按改动范围运行 CI

主 CI、安全扫描、VIP 入账和多机验收先运行 `changes`。它比较 PR 的 merge base 与 head（production push 比较 before/head），仅启动相关 job。后端改动仍执行完整后端单元、集成和 lint；前端改动仍执行完整前端关键测试、类型检查和 lint。主前端固定 GitHub runner，Node 堆上限 6 GiB。

范围在 `scopes.json` 中维护，包含源码、依赖锁文件及检查使用的辅助脚本。Markdown/RST 文档不计入应用源码指纹。job 命令、runner、环境变量、权限或依赖配置变化仍会触发对应检查；仅修改触发规则、归档工作流和本选择器时由 `CI selection rules` 验证。修改某个检查的依赖范围时应同时补充范围用例，不能为了转绿漏掉依赖。

对于同一 PR 的后续提交，选择器查询原 PR 最近 30 次对应工作流，只有相关 Git 文件对象和 job 定义完全一致、且对应 job 确实成功时才复用。production 合并则检查实际父提交的已成功 job。失败、取消、跳过、未完成以及其他 PR/fork 的记录不能复用。未显式 checkout PR head 的旧任务可能测试了另一棵合并树，也不复用；当前两项多机验收采用这一保守限制，只按范围跳过。每次决策在 job summary 记录原因和旧 run/SHA；复用表示旧证据适用于相同输入，不声称新 head 已重新测试。查询失败或取不到旧提交时，受影响检查正常运行。

手动 `workflow_dispatch`、`v*` tag 以及安全扫描的每周 schedule 强制执行对应工作流的全部检查，不复用旧结果。安全数据库随时间变化，因此每周安全扫描始终保留。选择器仅使用 `contents: read`、`actions: read`，不创建虚假的成功 check。

2026-12-06 删除 14 份独立 UI 验收工作流、15 个 job，活跃工作流从 151 份减少到 137 份。它们用于组件截图、固定旧版本前后对比或重复前端验收；显式 Vitest 用例已与根 Makefile 的 `FRONTEND_CRITICAL_VITEST` 逐项核对，继续由主前端 CI 执行。浏览器中的布局、交互和旧基线对照改为按需取证，不再随普通 PR 自动运行；取证脚本和测试源码保留。原工作流可从清理前的 production 提交 `acc68be3e3aa885a09dcf200836ed88f04bf9c01` 找回，恢复前核对基线与工具链。主 CI、安全扫描、Release 构建、多机验收和混合后端检查保持原状。

专用回归保留功能路径；共享提示 ID、类型登记和通用翻译由主前端检查覆盖，避免一处文案变更触发多个功能的后端/截图验收。历史 feature 分支 push 入口移除，有 PR 时自动按路径运行；需要独立验收可手动触发。

验证选择器只需：

```bash
python3 -m pip install PyYAML==6.0.3
python3 -m unittest discover -s .github/ci -p 'test_*.py' -v
```

它使用临时 Git 仓库和模拟 GitHub 返回值，覆盖删除、重命名、依赖变更、检查命令变更、旧成功复用、失败/API 异常回退及手动全量，不运行 Go/前端应用测试。

## Go 测试并行与耗时报告

后端选择器分别决定 `unit-test` 和 `integration-test`。单元测试在四个 GitHub 托管 runner 上按 package 分片，集成测试在独立 runner 同时执行；`test` 保留为汇总检查，任何应运行的分片失败、取消或跳过都会失败。复用单元测试证据要求四个分片全部成功，且源码、辅助脚本、分片权重和 job 定义一致；手动/tag 仍强制全量。整个旧 workflow 被新 head 取消时，汇总 job 也取消，避免 always() 任务在队列中阻塞后续运行；取消状态不算通过。

`.github/ci/go_tests.py` 从 `go list -tags=unit ./...` 动态发现全部包，再按 `go-test-weights.json` 的历史耗时从重到轻分配。新包按 1 秒估算并自动纳入；无测试包也保留。权重仅影响分配，不筛选测试。初始权重来自 [2026-11-17 的成功运行](https://github.com/ranxi2001/sub2api/actions/runs/44150112506)，其中 handler 581.520 秒、service 363.216 秒。包内用例尚未进一步拆分，因此单个重包仍可能决定单元测试关键路径。

单元测试的每个 package 显式使用 `-timeout=20m`，容纳已接近 Go 默认 10 分钟上限的 handler 全量套件；四分片仍运行全部用例，job 的 40 分钟上限继续生效。集成测试同样显式使用 `-timeout=20m`，容纳 repository 包内重复创建隔离数据库和执行完整迁移的累计耗时；仍运行全部用例，保留 `GOFLAGS=-p=1`、失败退出码和 job 的 45 分钟上限。

运行仍经过 backend Makefile：`test-unit-packages` 接收包列表，嵌套收款模块的 `test-collection` 在第 0 片执行一次；默认 `make test-unit` 仍包含两者。单元测试保留 Go 测试结果缓存。集成测试保留 PostgreSQL/Redis、Docker testcontainers 和 `GOFLAGS=-p=1`，增加 `-count=1` 确保外部服务检查实际执行。原先单独运行的 `TestUsageTrendAggregateTimezone` 已包含在完整集成套件内，不再重复启动仓库集成环境。每个单元分片和集成 runner 都安装并检查 redis-server，分别满足快照适配器和认证缓存跨进程 Pub/Sub 用例；服务容器不能替代这些用例自行启动的独立 Redis 进程。

缓存按 OS、架构、go.mod/go.sum、suite/分片与源码 SHA 分隔，按同一依赖和分片前缀恢复最近的编译缓存；各分片不竞争同一写入 key。相同 key 的成功重跑可直接命中。分片缓存未命中时，使用与 setup-go 相同的绝对路径和键格式，按当前 Go 版本/runner 镜像回退读取 production 已有的共享缓存（先匹配 go.sum，再匹配版本前缀），只向分片 key 写入；避免新 PR 因无法读取其他 PR 的专属缓存而完全冷启动。独立 runner 会增加总资源和冷启动开销；这里不变更 Runner 账户配额，也不使用生产服务器编译。

每个 job 输出 summary 和保留 14 天的 `go-unit-<shard>-<attempt>` / `go-integration-<attempt>` artifact：

- `*.jsonl`：原始 `go test -json` 事件流，可直接使用 jq；make 命令回显等非 JSON 文本保留在 `.log` 中。
- `*.log`：还原的测试输出；编译器 stderr 另见 Actions 日志。
- `timings.json`、`summary.md`：命令墙钟时间、退出码、package / case 最慢 30 项、pass/fail/skip 计数。
- `shards.json`：四片完整包列表，便于核对漏测或重新平衡。

[Go JSON 事件](https://pkg.go.dev/cmd/test2json)中的 Elapsed 不包含编译和 Runner 排队；命中测试缓存时可能回放之前的耗时，嵌套/并行用例也不能直接累加。评估加速应同时比较 Actions 的排队时间、job/step 墙钟时间及新报告，不能把四分片等同于四倍加速。首阶段保留完整回归，不引入基于依赖图的用例裁剪；慢测试时钟改造、进一步集成分片、Runner 扩容与发布缓存按采集结果另行评估。

## Issue #1177 临时 UI 验收归档

九个临时 UI/固定基线入口及多分组路由的一次性 UI job 收入 [历史归档](../workflow-archive/README.md#issue-1177-客户体验专属验收收尾)，成功候选和 run 在索引中逐项列出。原专属命令的 37 个缺失 spec 去重纳入根 Makefile 的主前端关键集；脚本和测试源码保留。`group-quality-routing.yml` 继续运行原 race 与 benchmark，只移走 UI job 和它的路径触发。主 CI、安全扫描与发布流程不变，#1191 已删除的旧入口不恢复。


## 2026-12-08 清理已完成的专属验收

按维护者要求直接删除 133 份固定历史基线、已合并 Issue/PR 的一次性验收与重复功能工作流；新增一份合并的协议回归，活跃入口由 143 份降为 11 份。删除清单及清理前提交见 `retired-workflows-20261208.json`，不再新增归档 YAML。旧的对照与截图脚本保留，按需从 Git 历史恢复对应入口；历史对照不会继续随日常 PR 重跑。

持续验证的归属：

- 主 CI 继续运行完整 Go 单元与集成套件、lint、部署脚本及发布工具检查；前端从关键子集改为完整 Vitest 套件，包含原功能工作流选中的组件用例，保留类型检查与 lint。
- `protocol-regressions.yml` 在当前候选 SHA 上运行特殊 build tag 的所有新增测试，包括请求代理、WS 所有权、续传、历史、错误、SSE 和配额路径。按文件集合与普通 unit 的差异发现测试，用 race detector 执行，要求每个根用例确实通过；PostgreSQL 与 Redis 均为隔离实例。常规 unit 测试仍由主 CI 执行。
- 主集成 CI 原有 Anthropic SDK/PostgreSQL、QQ Bot 数据库回归继续保留。Key risk、VIP 入账、嵌入式收款、重新登录运行时打包/部署、多节点 Caddy 与完整应用验收保留各自入口。
- Security Scan 与 Release 构建入口保留。正式发布仍需绑定发布候选 SHA 验证；此次清理不发布版本。

新协议工作流使用 PR 并发取消旧 head，避免过时任务继续占用队列。删除入口不等于测试通过，当前候选必须通过保留的检查后才可合并。

2026-12-09：按维护者要求，主 integration job 移除独立的 `QQ Bot PostgreSQL polling and race evidence` 步骤及对应脚本的触发依赖。QQ Bot 仍随完整 integration suite 执行，因此保留 `QQBOT_TEST_DSN` 与隔离数据库准备；取证脚本留作按需手动使用。
