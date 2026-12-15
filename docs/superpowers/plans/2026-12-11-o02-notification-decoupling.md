# O02 · 通知与维护任务解耦实施记录

**目标：** 让 Webhook/Telegram 的慢速或失败投递不再拖住站点业务终态和配置操作；投递状态、失败与积压必须可见且有界。

**范围：** 阶段3的O02本地交付。本轮只覆盖进程内异步投递、队列背压、持久化事件状态和运行指标；没有增加跨进程持久队列、外部告警验证或真实 Telegram/Webhook 现场投递。

## 采用方案

1. 新增 `internal/app/o02_notification_dispatch_test.go`，先以 RED 固定慢投递不阻塞业务/配置、队列满与失败可见、测试请求快照配置、关闭幂等与运行指标契约。
2. `dispatchWebhookEvent` 只复制配置快照并入队，不再持有 `webhookMu` 等待网络；后台单 worker 从有界队列串行投递，网络超时上限仍为 20 秒。
3. `handleWebhookTest` 只验证当前配置后可入队，网络发送交给同一个 worker；测试请求只等待自己的投递结果，配置读/写不再跨网络持锁。
4. 队列满时以 `dropped/notification_queue_full` 持久化事件状态，并累计丢弃计数与最近丢弃时间；投递失败保留 `failed` 事件状态和配置 `last_delivery_status`，冷却窗口内不会无限重发。
5. `runtimeMetricsSnapshot` 新增 `notifications` 队列快照和运行健康组件 `notifications`，展示队列深度、容量、丢弃与投递操作状态；沿用 `monitoring.OperationStats` 的脱敏 `last_error_code`，不返回 URL、Token、聊天 ID 或凭据字段。
6. `stopTasks` 幂等取消 worker；worker 使用自己的 WaitGroup，关闭时不会因同步测试等待而死锁。

## 验证记录（2026-12-11）

- 契约测试：新增 6 项 O02 契约，RED 后转 GREEN；目标 Webhook/O02 集合通过。
- 完整 Go：`go test -tags sonic ./internal/...` 全包通过、0 失败；`internal/app` 全包单独通过。
- 静态检查：`go vet -tags sonic ./internal/...` 退出 0。
- console：`npm test` **688/688** 通过，`npm run typecheck` 退出 0；O01 系统指标“无凭据字段泄漏”断言保持通过。
- 保留旧同步测试：低余额冷却与恢复测试以显式 inline 契约继续验证持久化状态，不作为业务路径的异步实现。

## 残余边界

- 进程重启后未投递的队列项不会自动恢复；本轮持久化的是失败/丢弃状态与事件冷却，不是可靠消息队列。跨重启续投需要 O03 的恢复集和持久 pending 账本另行设计。
- 单 worker 保证配置操作不被网络拖住，但通知吞吐有界；队列满只会记录丢弃，不做无限重试。
- 真实 Telegram/Webhook 站点连通性、外部告警送达和长期积压观察尚未验证，不以合成 httptest 替代。
- 控制台尚未新增通知队列面板；当前通过 `/admin/runtime-metrics` 与 `/system-api/runtime-metrics` 暴露只读指标。
