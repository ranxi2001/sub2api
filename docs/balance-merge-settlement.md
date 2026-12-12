# 个人余额合并结算灰度

默认关闭，名单为空。迁移 419 只新建待结算表和索引，不改历史账目。各节点先升级到支持该表的版本，按共享数据库统一配置名单，再逐节点开启。以下为虚构用户示例。

```yaml
billing:
  balance_merge_settlement_user_ids: [123456]
  balance_merge_settlement_enabled: true
```

- 只处理名单内主站个人钱包的普通按 Token 用量。团队钱包、个人转账租约、分站、代理分成、订阅、媒体、无报价、旧 journal 和直接 Apply / ApplyBatch 保留原结算路径。名单为空时禁止开启。
- 去重、原始报价、用量、Key / 账号 / 平台配额和待扣事件同事务提交。平台配额沿用请求时间窗口。后台按 250 ms 周期竞争数据库事务锁，每批最多 256 条，满批立即继续。按用户对八位小数金额求和，批量更新余额，同事务写实扣凭据并移除对应事件。已配置自动授信的用户按批末余额评估一次。
- 用量可先于账面余额和实扣凭据可见。灰度名单的准入与在途预留从同一数据库快照读取余额减待扣总额，含退避中的事件。个人转入团队时也扣除待结算金额。保留原有在途估算，未增加硬预授权。并发请求尚未提交的实际费用、估算误差和其他直接读取账面余额的操作仍可能引入透支。
- 不按队列深度、年龄暂停用户请求或自动切换全站同步扣款。积压会增加准入查询成本和余额显示延迟。异常批次回滚到保存点后有限次拆分，延后重试的事件保留原金额，退避 1 至 256 秒。软删除用户或损坏的报价需人工核对。入队事务本身失败仍须对账，不自动重放上游请求。

## 观察与回退

检查日志中的 `billing balance settlement lag` 和 `billing balance settlement transaction failed`。通过只读查询按用户核对积压、最老事件和重试次数。

```sql
BEGIN READ ONLY;
SET LOCAL statement_timeout = '3s';
SET LOCAL work_mem = '4MB';
SELECT user_id, count(*) AS pending, sum(amount_usd) AS pending_usd,
       now() - min(created_at) AS oldest, max(attempts) AS max_attempts
FROM billing_balance_settlements GROUP BY user_id;
COMMIT;
```

灰度时用同一时间窗口的请求标识核对上游成功数、用量、报价和实扣，观察数据库锁等待以及积压能否回落。持续积压时检查消费者、数据库和异常凭据，不清表、不手工重复扣款。回退时先分节点关闭开关并保留完整名单，消费者会继续清算。确认所有写入节点均已停止入队且队列为空后，才移除名单或回退旧二进制。旧版无法处理残留事件。关闭后逐笔更新余额可能重新产生热点行锁。
