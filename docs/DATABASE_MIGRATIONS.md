# 独立迁移与业务启动

`-migrate-only` 只连接 PostgreSQL、应用当前二进制内嵌的 SQL 迁移后退出；`-check-migrations` 在 PostgreSQL 只读事务中检查迁移历史后退出。两者都不启动 HTTP、Redis、OAuth、管理员初始化或后台 worker。仍需 PostgreSQL 数据库预先存在；迁移命令不创建数据库或管理员。

```sh
# 使用和应用相同的配置文件/数据库；只运行一个迁移 job。
CONFIG_FILE=/etc/sub2api/config.yaml /opt/sub2api/sub2api -migrate-only
CONFIG_FILE=/etc/sub2api/config.yaml /opt/sub2api/sub2api -check-migrations
```

配置来源沿用 `CONFIG_FILE`，未指定时依次搜索 `DATA_DIR`、`/app/data`、当前目录、`./config`、`/etc/sub2api`。`DATABASE_*` 环境变量覆盖 YAML 和默认值；时区使用 `TZ` 优先于 `TIMEZONE` / `timezone`。迁移命令只加载数据库和时区配置，未提供 JWT 或无效 Redis/OAuth 配置不会阻止迁移。YAML 语法、数据库字段和非法 `migration_mode` 仍会导致失败。不要把密码放在命令行参数中。

```yaml
database:
  migration_mode: apply # 默认值，旧部署继续在启动时自动迁移
```

`DATABASE_MIGRATION_MODE=validate` 将**正常业务启动的迁移阶段**切换为只读检查：检查通过才继续启动，缺少历史表、待执行迁移、未知历史或 checksum 漂移则失败。该模式跳过首次安装和 `AUTO_SETUP`；显式 `-setup` 与之冲突，退出 2。正常启动后仍会执行既有密钥/业务初始化和业务写入，不能用此设置代替数据库只读角色。需要首次管理员初始化时，先完成一次受控的普通 `apply` 启动或安装流程。

显式 `-migrate-only` / `-check-migrations` 决定本次命令的行为，优先于合法的 `migration_mode`；例如在 follower 配置为 `validate` 的环境中仍可显式运行 `-migrate-only`。迁移命令不可与另一个迁移命令、`-setup`、`-version`、Mihomo 命令或位置参数组合。未知 mode 不会退回 apply。

| 退出码 | 含义 |
| --- | --- |
| 0 | 应用迁移完成，或检查全部通过 |
| 1 | 配置、连接、SQL、锁或历史检查失败；查看带文件名的诊断 |
| 2 | CLI 用法错误、互斥参数，或 `-setup` 与 validate 冲突 |

apply 继续使用现有 PostgreSQL 独占 advisory lock、事务/`_notx.sql` 路径、索引失败恢复及 checksum 白名单；不会修改既有 SQL 文件。check 使用同一锁 ID 的事务级共享锁；有 migrator 正在持锁时立即失败，等待迁移 job 成功退出再重试。check 不运行建表、Atlas 对齐、索引修复或历史补写，事务由 PostgreSQL 强制只读。

已知 fork 重命名同时核对旧 journal checksum 和当前内嵌文件的固定摘要：SQL 等价时旧名可代表已执行；SQL 不等价时允许保留已核实旧记录，但仍要求当前迁移已执行。其他未知行一律失败，不自动删历史或放宽 checksum。apply 沿用既有执行逻辑，旧名不会改写为新名；恢复时应使用对应来源的二进制、核实历史和修正版本，勿手改 journal 绕过检查。

## 多节点部署示例

1. 固定同一版本/提交和镜像摘要，确认迁移与旧节点并存的兼容性；数据库与业务数据的备份按部署策略执行。
2. 由一个 leader / 部署 job 运行 `-migrate-only`，确认退出 0。命令有 10 分钟总超时，超时必须检查日志和实际迁移状态，不能继续启动 followers。
3. 各 follower 使用相同二进制和 `DATABASE_MIGRATION_MODE=validate` 启动。所有节点检查通过后再接流量。不要把尚未完成的 schema 升级伪装为健康。
4. 回滚旧二进制前核对迁移兼容性；新 journal 对旧二进制可能是未知历史。仅回滚二进制不能回滚数据库。

使用现有 Compose 的例子（命令替换镜像 CMD，保留原 entrypoint；不会发布宿主端口）：

```sh
docker compose run --rm --no-deps sub2api /app/sub2api -migrate-only
docker compose run --rm --no-deps sub2api /app/sub2api -check-migrations
```

在自用 override 文件中为业务服务设置策略，再使用同一个 override 启动服务。仅把变量放进 `.env` 不代表 Compose 自动传入容器：

```yaml
services:
  sub2api:
    environment:
      DATABASE_MIGRATION_MODE: validate
```

本改动不自动改动已有 Compose 的启动策略，也没有部署到生产。没有新增数据库迁移。单元测试覆盖参数/配置，主 CI 的 integration suite 使用独立 PostgreSQL 容器/数据库检查 CLI 独立退出、只读事务、锁竞争、事务失败恢复、notx、历史及 checksum 诊断。
