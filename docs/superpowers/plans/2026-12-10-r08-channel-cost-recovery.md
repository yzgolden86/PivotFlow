# R08 · 渠道日预算可靠恢复实施记录

**目标：** 渠道每日费用不再依赖可丢日志恢复；启动读取失败时，有日限额渠道停止准入，无限额渠道继续工作；重放同一费用事件不得双计。

**范围：** 阶段0–4个人体验主线的 R08。严格预算预留、退款、双活动实例、真实上游与生产部署不在本项完成结论内。

## 采用方案

1. 新增 `channel_cost_events` 独立账本。事件 ID 由渠道、业务日桶、请求 ID 和尝试号稳定派生；金额和时间参与 payload hash。相同 ID/相同 payload 幂等成功，相同 ID/不同 payload 返回 `storage.ErrChannelCostConflict`。
2. 请求完成时先把有效费用写入独立账本，成功后才更新内存成本缓存。日志队列满或普通日志写失败不再抹掉已发生费用；账本写失败则本次费用不参与软预算，明确记录 WARN。
3. 启动恢复优先从独立账本按精确日桶读取。加载失败时 CostCache 进入 unknown 并做三次有界重试；unknown 下所有配置日限额渠道从候选池与旧过滤器路径排除，无限额渠道保留。
4. 日桶使用 `YYYY-MM-DD` 字符串和进程业务日期；当前费用语义固定 USD，本项没有多币种换算。

## 关键文件

- `internal/model/channel_cost.go`：稳定事件 ID、payload hash 与校验。
- `internal/storage/sql/channel_cost.go`：幂等写入、冲突检测、日桶汇总。
- `internal/storage/schema/tables.go`、`internal/storage/migrate.go`：`channel_cost_events` 表与迁移。
- `internal/app/cost_cache.go`：ready/unknown 状态与业务日桶。
- `internal/app/server.go`：启动时独立账本恢复、有界重试、请求完成时先落账本。
- `internal/app/route_selection.go`、`internal/app/selector_cooldown.go`：unknown 时限额渠道 fail-closed。

## 验证记录（2026-12-10）

- RED：写账本失败时旧实现仍更新缓存；目标测试失败于 `cost cache after durable write = 0`。证据：`.superpowers/sdd/2026-12-10-r08-channel-cost-recovery/task-3-red-behavior.log`。
- 独立账本真实 SQLite：`TestR08ChannelCostEventReplayDoesNotDoubleCount` 覆盖幂等重放、冲突、跨日隔离、关闭重开持久化，通过。
- 应用层：`TestR08DurableCostLedgerWriteFailurePreventsCacheAndLog`、`TestR08CostLoadFailureKeepsLimitedChannelOutOfPool`、`TestR08CostCacheStatusTransitions`、旧成本过滤回归均通过。
- 完整 Go：`go test -tags sonic -p 1 ./... -count=1 -failfast -json` 通过，42个包启动、6084个测试通过、0失败。证据：`.superpowers/sdd/2026-12-10-r08-channel-cost-recovery/full-go.json`。
- 静态检查：`go vet -tags sonic ./...` 通过。证据：`.superpowers/sdd/2026-12-10-r08-channel-cost-recovery/go-vet.log`。
- 控制台：`npm run typecheck` 通过，`npm test` 638/638，`npm run build` 通过。

## 残余边界

- MySQL/PostgreSQL 表与 SQL 按现有方言模式实现，但本轮没有真实数据库服务验证。
- race detector 本机缺少 gcc，不能声称通过。
- 本项是完成后计费的软预算，不提供严格预留、退款或跨实例一致配额。
- 真实部署、真实上游和72小时/7日运行不在本轮结论内。
