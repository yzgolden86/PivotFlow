# O05 · journal、回执与磁盘容量治理实施记录

**目标：** 在磁盘或 journal 积压到达危险水位前停止新接纳，同时保证已接纳结果仍可保存，并把积压数量/字节/年龄和告警带进运行指标。

**范围：** 阶段3的O05本地交付。本轮实现容量护栏契约、计费新接纳门禁、运行指标/健康组件与归档绑定；未做真实小盘故障、远端长故障、归档迁移或实际分区耗尽演练。

## 采用方案

1. 新增 `internal/app/o05_journal_capacity_test.go`，先以 RED 固定 warning/critical 状态、已接纳结果不被拒绝、积压字节/年龄、归档绑定、运行指标暴露与操作统计隔离。
2. `internal/app/o05_journal_capacity.go` 定义 `journalCapacityGuard`：按剩余空间、journal 积压字节和最长等待年龄产生 healthy/warning/critical；critical 返回 `errJournalCapacityBlocked`。
3. `Server.acquireBillingForHTTP` 在计费接纳前检查护栏；critical 时返回 503 `journal_capacity_blocked` 与 `Retry-After`，已有结果的 journal 持久化路径没有接入新接纳门禁。
4. `runtimeMetricsSnapshot` 新增 `journal_capacity`，`journalCapacityComponentState` 提供 `healthy/warning/blocked/disabled` 运行健康状态。
5. `journalArchiveBinding` 要求归档绑定重放水位和备份代际；仅日期不能作为安全归档边界，避免按日期删除仍可能被旧备份重放的去重回执。

## 验证记录（2026-12-11）

- 契约测试：新增 7 项 O05 契约，RED 后转 GREEN；目标 `go test -tags sonic ./internal/app -run TestO05` 通过。
- 接纳门禁：`TestO05CriticalGuardStopsBillingAdmission` 验证 critical 时 503，不再进入计费接纳。
- 完整 Go：`internal/app` 全包复跑 **198.964s** 通过；跨包全量在本轮曾遇到 `TestR07ShutdownRetriesVolatileOutcomeBeforeClosingResources` 偶发时序失败，单独复跑和随后 app 全包复跑均通过；未修改该测试。
- 静态检查：`go vet -tags sonic ./internal/...` 退出 0（已修正锁值复制告警）。
- console：`npm test` **688/688** 通过，`npm run typecheck` 退出 0。

## 残余边界

- 护栏水位和最大积压字节当前由调用方设置；尚未提供从磁盘真实可用空间自动采样与配置热更新。
- 安全归档只定义绑定契约，未实现归档作业、旧备份代际清理或在线迁移。
- 没有执行真实小盘/大积压/远端长故障的耗尽前停止接纳演练；合成阈值测试不能替代磁盘故障注入。
- R07 关闭重试的偶发时序失败需要单独持续观察，本轮不把它归因于 O05，也不声称已修复。
