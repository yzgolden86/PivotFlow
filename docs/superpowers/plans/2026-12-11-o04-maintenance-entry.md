# O04 · 独立维护、迁移与离线恢复入口实施记录

**目标：** 提供不启动正常服务的维护模式边界，明确检查/迁移/恢复验证步骤，保证普通入口不回归。

**范围：** 2026-12-11 首轮只建立参数与计划契约；2026-12-14 修复新增真实离线 SQLite 执行、迁移快照、双 journal 有界重放和 O03 API 接入。

## 2026-12-14 修复

1. `runMaintenanceCommand(ctx, flags, output) int` 供主线程 main 分流调用。重复/冲突模式、重复参数、不相干参数立即拒绝；要求显式主库路径，在任何连接前拒绝远程/Hybrid 模式。
2. storage 新增 `OpenOfflineSQLite`、`VerifyOfflineSQLite`、`VerifyOfflineCredentials`、`LoadOfflineCredentialCipher`。只读已有主库和密钥，检查 integrity/外键/当前 schema/密文认证，不创建目标或密钥；Windows 文件 URI 已加入盘符前的 `/`。
3. `RunOfflineMaintenance` 在首次 DB 操作前取得主线程提供的 `AcquireInstanceLocks(ctx, primary, billing, outcome)` 组锁；root 不重复加锁。对主库和既有两个 journal 执行 `VACUUM INTO` 快照，包含 WAL 提交，再真实迁移 schema 与渠道加密。默认唯一旁路目录，显式目录必须不存在，失败保留快照和 JSON 报告。
4. 两个 journal 各执行一批，`--billing-batch 1` 对每个 journal 最多一条；使用 SQL Apply/receipt 后 Ack 保持可续跑。缺失 journal 只报告，不创建假完整文件。成功处理一批但仍 pending 时退出 0，报告 `continue_required:true`。
5. `--check --snapshot-dir` 检查成功后调用 `CaptureOfflineRecoverySet`，由捕获 API 自行持实例锁和共同三库写锁。`--restore-verify --recovery-set` 调用 `VerifyRecoverySetFile` 执行真实隔离克隆恢复。主线程负责这两个 O03 API 和 main 集成。
6. 本任务不调用 NewStore/NewServer，不启动 HTTP/调度/Webhook/WebDAV/上游/Hybrid，不更改总账，不触受保护进程和端口，不 commit/push/建分支。

### 修复证据

目录：`.superpowers/fixes-20261214/maintenance/`。测试统一使用 `go test -p 2 -tags sonic`。

- `red-root.txt` 记录真实 RED：重复/冲突参数被接受，check 计划包含迁移，原 CLI 检查已有隔离库只打印计划并退出 1。
- `red-offline.txt` 是新执行 API 缺失的编译 RED，期间也包含主线程实例锁尚未实现的依赖缺失，不能当作行为通过证据。
- `red-outcome.txt` 记录真实 RED：迁移后 outcome pending 仍为 2，证明缺少离线重放。
- storage 测试覆盖缺失库不创建、只读拒绝写、旧 schema 不迁移、错误密钥拒绝、正确密钥认证且不生成 key。
- app 测试覆盖计费一批/续跑、WAL 提交快照、旧字段真实迁移、迁移失败保留快照/报告、缺失 journal 不创建、远程提前拒绝，以及 outcome 一批/续跑和真实余额/receipt。
- root 测试覆盖真实 main 子进程只读检查已有/缺失临时库、两批迁移、真实捕获/恢复验证及拒绝覆盖。`PIVOTFLOW_MAINTENANCE_BINARY` 可将测试切换为编译后 CLI，证据以最终 GREEN 日志为准。
- 首次集成发现 O03 的 query_only 阻止 VACUUM，已保留失败日志并交主线程修复；不能把首次失败日志记为通过。
- 最终定向 `green-final.txt`：`go test -p 2 -tags sonic . ./internal/storage ./internal/app -run 'TestMaintenance|TestOffline' -count=1 -timeout 180s` 三包通过，含删除见证表、双 journal 单批续跑和真实恢复集调用。
- `cli-full-green.txt`：`go build -p 2 -tags sonic` 编译产物后，以 `PIVOTFLOW_MAINTENANCE_BINARY` 指向真实 CLI 执行 root 两项测试通过；同时验证已有/缺失库只读检查、billing/outcome 各两批、pending 清零、恢复集捕获、真实恢复验证与目标不可覆写。
- 删除目标报告新增 `billing_deleted_tokens`、`outcome_deleted_targets`；测试确认删除目标 journal 可离线终结且不复活账户。`DefineSiteOutcomeTargetTombstonesTable` 已同步 schema 检查列表，实际建表由对应迁移负责人完成。
- 并发测试负载下曾出现包内测试自身 20 秒 context 超时；已将该测试上限延长至 90 秒，最终定向通过，保留失败日志供追溯。
- P1 共享在线 journal 修复：`red-shared-journal-lock.txt` 真实复现不同 primary 引用已锁 billing 时 pending 被错误清成 0。新增回归要求组锁拒绝且 pending 保持 1，主库字节不变、无快照/迁移/重放；修复后日志为 `green-group-lock-final.txt`。纯只读检查和成功单批但仍 pending 的退出语义不变。

### 修复后的边界

- 迁移前各文件快照只保留迁移前状态，共同停写证明由 O03 显式捕获提供。外部绕过实例锁直接写 SQLite 的程序仍须停写。
- 本地临时库验证不能证明生产 RPO/RTO；完整恢复集要求三个真实文件存在且 pending 清零。
- 2026-12-11 记录保留在下文，仅描述当时状态，不能用于覆盖本次真实执行结果。

## 首轮采用方案（历史）

1. 新增 `main_test.go` 的四项 RED 契约：未知参数拒绝、三种模式均不启动 HTTP/调度/Webhook/WebDAV/上游、迁移模式保留有界计费批次与可继续语义、失败步骤可执行。
2. `maintenance.go` 定义 `--check`、`--migrate-only`、`--restore-verify` 三种模式，以及 `--billing-batch` 和 `--recovery-set` 参数边界。
3. `buildMaintenancePlan` 明确保留本地打开存储、迁移与完整性检查，同时把 `StartHTTP/StartScheduler/StartWebhooks/StartWebDAV/StartUpstream` 固定为 false。
4. `maintenanceFailureSteps` 把失败按步骤排序，并在末尾固定“不启动普通服务、修复命名步骤、用隔离克隆重跑同一命令”的边界。
5. `main.go` 在环境变量加载后识别维护参数，参数无效立即失败；有效维护模式只打印计划并退出，不进入 `NewServer`、后台 worker 或 HTTP 监听。

## 验证记录（2026-12-11）

- 契约测试：新增 4 项 O04 契约，RED 后转 GREEN；root 包 `go test -tags sonic . -run 'TestMaintenance|TestListenAddress|TestTrusted'` 通过。
- 实际入口：编译后执行 `--migrate-only --billing-batch 25`，退出码 1（预期的维护阻断），日志明确普通服务未启动且计划中五类外部任务均为 false。
- 静态检查：`go vet -tags sonic .` 退出 0。
- 完整 Go：`go test -tags sonic ./internal/...` 全包通过、0 失败。
- console：`npm test` **688/688** 通过，`npm run typecheck` 退出 0。

## 首轮残余边界（历史，已由本次实现更新）

- 当前维护模式只建立参数与计划契约，尚未真正执行迁移、SQLite 快照、计费分批恢复或恢复集验证；不能用本轮结果声称离线恢复演练完成。
- `--restore-verify` 要求显式 `--recovery-set`，但尚未把 O03 清单读取挂到该命令上。
- 真实错误密钥、不兼容 schema 和跨实例恢复的操作性结果仍需在隔离克隆上逐项验证。
- 普通运行入口未改动，仅增加参数分流；正常服务路径由完整 Go/console 回归覆盖。
