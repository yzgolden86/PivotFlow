# 维护与 PivotFlow 同步

## 离线 SQLite 维护命令

维护入口直接操作已有 SQLite 文件，不构造 Server，不启动 HTTP、调度器、Webhook、WebDAV、上游请求或 Hybrid 同步。必须显式提供 `--sqlite-path` 或 `SQLITE_PATH`，避免隐式落到默认业务库。MySQL/PostgreSQL 或 Hybrid 环境在任何数据库连接之前报错；先清除 `PIVOTFLOW_MYSQL`、`PIVOTFLOW_POSTGRES`、`PIVOTFLOW_ENABLE_SQLITE_REPLICA`，再使用隔离副本。

```powershell
# 路径均为停服后的隔离副本；密钥通过既有文件或进程环境提供，不写入命令行。
$env:SQLITE_PATH = 'E:\offline-copy\pivotflow.db'
$env:FUSION_MASTER_KEY_FILE = 'E:\offline-copy\fusion-master.key'
./pivotflow.exe --check
./pivotflow.exe --migrate-only --billing-batch 1
./pivotflow.exe --check --snapshot-dir 'E:\offline-copy\verified-recovery-set'
./pivotflow.exe --restore-verify --recovery-set 'E:\offline-copy\verified-recovery-set\recovery-set.json'
```

- `--check` 使用 `mode=ro` 和 `query_only` 检查 integrity、外键、当前 schema 表/列类型与已有密文认证，不迁移、不建目标、不生成密钥。无密文的空凭证库可以在未配置密钥时检查；恢复集捕获始终要求已有密钥。
- `--migrate-only` 在首次打开数据库之前，由 `RunOfflineMaintenance` 一次取得主库、billing、outcome 三路径的组实例锁；任何一个文件被服务或维护进程持有即整体拒绝，防止不同主库引用同一个在线 journal。之后通过 `VACUUM INTO` 将 WAL 中已提交的数据纳入独立 SQLite 快照，再执行当前 schema 与渠道凭证加密迁移。密钥只能来自已有环境或文件。默认在主库旁建立唯一的 `主库文件名.maintenance-*` 目录；显式 `--snapshot-dir` 必须尚不存在，不覆盖现有目录或原文件。主库及存在的两个 journal 均保存迁移前快照；失败保留快照和 `maintenance-report.json`。
- 每次迁移最多对 billing、site outcome 各处理一批，`--billing-batch` 为每批事件数，范围 1–1000、默认 100。先提交主库 receipt，再确认 journal；中途失败可重跑，已提交 receipt 防止重复计费或重复应用站点结果。已删除 token 使用既有终结语义处理，并计入 `billing_deleted_tokens`。站点删除目标由 `ApplySiteOutcome` 的 receipt/删除见证语义处理。命令不会启动任何 provider 请求。
- 报告包含 `billing_processed`、`outcome_processed`、`billing_deleted_tokens`、`outcome_deleted_targets`、两个 pending 数与 `continue_required`。成功处理一批后即使仍有 pending，退出码仍为 0，并明确 `continue_required:true`；应继续同一迁移命令直到两个 pending 为零。缺失 journal 通过 `*_journal_present:false` 报告，绝不伪造新 journal；它不构成完整恢复集。
- `--check --snapshot-dir` 仅在检查成功后调用 `CaptureOfflineRecoverySet`；该 API 自行取得实例锁并持有三源写锁，捕获真实主库、billing 和 outcome journal，绑定 hash、密钥与程序信息，并在隔离克隆上恢复验证。三个源文件必须已有且不同，pending 必须排空，显式目标必须不存在。默认 `--check` 不生成恢复集。
- `--restore-verify --recovery-set` 调用 `VerifyRecoverySetFile`，进行真实隔离克隆恢复与 journal/receipt 验证；没有完整 hash 证据的旧清单不能作为真实离线恢复证明。该模式不打开 `SQLITE_PATH`，也不接受主库/journal/snapshot 参数。

独立 journal 默认与显式主库同目录，文件名为 `billing-pending.db`、`site-outcomes.db`。可用 `--billing-journal` / `PIVOTFLOW_BILLING_JOURNAL_PATH`、`--outcome-journal` / `PIVOTFLOW_SITE_OUTCOME_JOURNAL_PATH` 指定既有文件。维护参数拒绝重复模式、冲突模式、重复参数与不相干参数：`--billing-batch` 仅供迁移，`--recovery-set` 仅供恢复验证。

请先正常停服并确认排空，再维护隔离副本。实例锁能排除采用同一锁协议的服务进程；直接绕开锁协议写 SQLite 的外部程序仍需由操作者停止。迁移快照用于保留迁移前各文件，不单独声称三文件共同停写屏障；共同屏障由显式恢复集捕获实现。恢复验证报告 `target_proven:false` 不应解读为已经证明生产 RPO/RTO。

## 三个独立来源

1. PivotFlow 站点控制面、Provider 适配器、存储和控制台。
2. PivotFlow 路由选择器、冷却、Key/URL 调度和代理链路。
3. `internal/protocol/cliproxy` 的纯协议转换快照。

它们不能用同一种“直接覆盖目录”方式升级。

## 跟踪 PivotFlow 上游

建议每次上游发布都记录：版本/提交、变更范围、是否触及 selector、cooldown、proxy、protocol 或数据结构、对应测试和回滚点。只同步与核心路由相关的改动；上游 UI、配置、认证和自动更新逻辑不应直接覆盖 PivotFlow。

## 同步前检查

```bash
git fetch --tags upstream
git diff <last-reviewed>..<candidate> -- internal/app internal/cooldown internal/protocol
go test -tags sonic ./internal/protocol/...
go test -tags sonic ./internal/app ./internal/storage/sql
```

CLIProxyAPI 转换快照必须按 `internal/protocol/cliproxy/UPSTREAM.md` 的固定提交流程同步，生产源文件和同步测试必须来自同一个提交。

## 不做自动覆盖的原因

PivotFlow 在上游代码之外增加了站点控制面、凭证加密、投影绑定、公告、签到、Webhook 和中文控制台。自动把上游目录覆盖回来，容易重新引入旧品牌、旧路由入口或破坏数据边界。因此版本检查只读，合并必须人工审核和回归。

## 发布入口

当前仓库使用 `main`、`yzgolden86/PivotFlow` 和 `ghcr.io/yzgolden86/pivotflow`。发布 Skill 和实际发布目标均已统一为 PivotFlow；任何重新出现的 `master` 或其他仓库发布目标都应视为配置回退。
