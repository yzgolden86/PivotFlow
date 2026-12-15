# O06 混合存储历史复制可恢复实现与验证

日期：2026-12-11

## 目标与边界

- 按[产品体验主线计划](2026-12-07-product-polish-master-plan.md) O06，让混合部署的历史复制缺口、最早未复制位置和持久游标/outbox 可见并可幂等补齐。
- 普通日志与完整请求历史复制独立治理；Token 结算与回执保持原路径，不因历史 outbox 重放状态变化。
- 本地 SQLite 是本地可读的权威历史；远端主库是尽力复制副本。只有本地记录不等于远端备份完整。
- 纯 SQLite 不报告混合复制、不要求 outbox，也不引入额外服务。

## 实现

- `internal/model/hybrid_replication.go`、`internal/storage/schema/hybrid_replication.go`、迁移注册与 `internal/storage/sql/hybrid_replication.go`：本地历史与 outbox 同事务提交；远端事件回执与历史同事务；两条通道各自保存连续确认游标。
- `internal/storage/o06_hybrid_replication_recovery.go`：`HybridReplicationGap()` 只读取缓存摘要；`ReplayHybridReplication()` 轮流处理日志和请求历史，单轮上限 100 批，失败事件保留且不阻断另一通道。游标不能越过同通道较早缺口，已确认载荷清空，连续确认标记可清理。
- `internal/storage/hybrid_store.go`：内存队列用于加快投递，每批本地历史在入队前已持久保存。每秒检查一次，每轮最多 16 批；队列未执行、溢出、关停或进程退出不丢弃磁盘 outbox。`CleanupLogsBefore` 遇到未确认或状态未知时阻断两端清理，远端清理等待不占用本地历史写锁。
- `internal/storage/sync_manager.go`：启动日志快照替换前，在本地事务内检查待确认日志；有缺口时保留本地窗口并记录恢复未完成，请求摘要继续按请求 ID 合并。
- `hybrid_channel_tombstones`：渠道、站点/账号级联删除在同事务记录持久代际，复制载荷携带原代际。删除或重建后旧事件不复活日志，混合批次中的存活渠道仍可复制，整个事件照常确认。启动配置恢复同步主库删除代际，避免本地曾漏掉删除后误吞新日志。
- 远端日志、事件回执与安全的 Key 健康观察同事务保存；按当前实际凭据 SHA-256 匹配，遵守时间顺序、跳过本地准入失败与 `SkipKeyHealth`。载荷只携带固定健康状态和原因，错误摘要中的本批已知凭据及 JSON 转义形式被脱敏，调试正文仍只存本地。
- `internal/app/runtime_health.go` 与 `internal/app/o06_hybrid_replication_health_test.go`：运行指标新增 `hybrid_replication` 和健康组件 `hybrid_replication`；仅复制脱敏字段，不输出游标正文、数据库路径或错误原文。
- 控制台 `types.ts`、`runtimeHealth.ts`、`HealthPage.tsx`：新增历史复制缺口卡片，显示缺口、outbox 待重放、最早未复制时间，并明确本地权威历史与远端备份的边界。
- `docs/request-history.md`、`docs/runtime-health.md`、`docs/backup-recovery.md`：同步复制边界、保留期保护与恢复核对说明。

## TDD 与验证

先写 `internal/storage/o06_hybrid_replication_recovery_test.go` 与 `internal/app/o06_hybrid_replication_health_test.go`，确认 RED 后实现到 GREEN。覆盖：

- 主库关闭后三条请求历史复制失败，缺口为 3，outbox 为 3，最早未复制位置对应第一条本地记录。
- 重开隔离后的主库并两次重放：第一次补齐，第二次幂等；缺口清零，不新增普通日志，主库请求历史只有一条。
- 存在未复制记录时保留期清理被阻断，本地记录不被静默删除。
- 纯 SQLite 的 `StorageRuntimeStats` 不报告启用复制，零值快照不要求 outbox。
- 运行健康把缺口显示为 `warning/replication_gap`，状态读取失败显示 `unknown/storage_unknown`，没有缺口时最早时间为 0；诊断 JSON 不包含原始游标位置或载荷。
- `o06_hybrid_restart_test.go`：关闭并重开本地/远端文件型 SQLite，检查限额重放与游标持久；另用独立子进程直接退出，验证未执行及溢出队列可从磁盘恢复。
- ACK 丢失重放普通日志不重复，毫秒时间、usage、费用和凭据哈希保持；调试正文和明文 Key 不进入载荷，历史重放不触及 `token_settlements`。
- 乱序确认不能跨越同 lane 早期缺口；本地 outbox 写失败回滚历史，远端历史写失败回滚回执；取消保留待确认批次。
- 错误事件身份、空载荷、lane/数量不匹配、校验失败均不生成回执；本地状态读取恢复后自动重新读取并重试。
- `o06_replay_isolation_test.go`：重启后日志持续失败仍给请求摘要投递机会；主库清理被锁等待时，本地日志与摘要仍可在刷盘预算内提交。并发相关四项测试重复 5 次通过。
- `o06_sql_review_test.go`：渠道删除、站点/账号级联删除、同 ID 重建和双库重开后的旧日志不复活；混合批次/代际回滚、健康次序/凭据替换/skip/持久回执、健康写失败同事务回滚、凭据回显及转义脱敏均先 RED 后 GREEN。
- 启动代际同步先复现“主库已重建渠道，本地未同步删除代际，新日志被确认却没有远端行”，再加入配置恢复表；O06/SyncManager 全目标复验通过（66.345 秒）。

命令与结果：

```powershell
go test -C $root -tags sonic ./internal/storage -run TestO06 -count=1
go test -C $root -tags sonic ./internal/app -run 'TestRuntimeHealthMissingStorageMetricsStayUnknown|TestO06' -count=1
go test -C $root -tags sonic ./internal/storage ./internal/app -count=1
go vet -C $root -tags sonic ./internal/storage ./internal/app
npm --prefix "$root\console" test
npm --prefix "$root\console" run typecheck
```

本轮目标测试通过，`storage` 全包通过（83.624 秒）、`storage/sql` 全包通过（106.477 秒）、`app` 全包通过（370.078 秒），storage/app `go vet` 通过。首次 storage 全包仅旧清理断言与新保护合同冲突，已将其改为“本地状态未知时保留远端”后复验通过。独立审查 5 项 Important 均已通过相应失败测试关闭，两项文案/单位问题同步修正。控制台最终 695/695、typecheck、build 通过；证据位于工作区上级 `.tmp-o06-*.log`。最终全仓 `go test -tags sonic ./... -count=1 -json` 退出 0，6,211 通过、6 跳过、0 失败，无未结束包/测试；全仓 vet 与后端 build 退出 0。[整合证据与跳过项](../../research/2026-12-11/O06-O07-verification.md)。

## 残余边界

- 旧版本的进程内 outbox 不满足重启恢复，旧完成标记已撤回。本轮已实现 SQLite 持久 outbox、两条通道游标与远端回执；它不能补回升级前已丢失的内存任务。
- `gap_count` 是待确认记录写入数，`outbox_pending` 是待确认批次数；ACK 丢失时远端可能已保存该批次，因此缺口数不等同于已证实远端缺失的唯一行数。
- 内存投递队列和单轮恢复批次有界；磁盘 outbox、远端幂等回执没有独立容量上限，长期故障要观察本地/远端磁盘。回执不能任意删除，否则旧备份重放可能再次插入已接收历史。
- 合成 SQLite 断连与目标测试不等价于真实 MySQL/PostgreSQL 网络故障、长时断连超过队列容量后的现场演练。
- UI 显示“历史复制缺口”，不承诺远端备份完整；财务结算仍需独立核对 journal、回执和待处理数量。
- 已发布旧载荷不追溯补健康快照或清洗；本轮错误摘要脱敏针对本批已知凭据，不声称识别任意未知秘密。
