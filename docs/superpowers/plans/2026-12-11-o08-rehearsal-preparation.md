# O08 · 隔离运行演练准备与中文 runbook

> 本文只交付 O08 演练工具准备。总纲 O08 的至少 72 小时合成持续记录和经授权部署 7 日观察均未完成；短测不替代长期验收。

**依据：** [总纲 O08](2026-12-07-product-polish-master-plan.md)。只新增 O08 脚本、本文和专属测试/日志；不改总账、O06/O07、公共测试，不安装、不联网、不提交。

**方案：** `scripts/o08rehearsal` 提供标准库 Go runner，PowerShell 为入口；编排既有真实行为测试，不自建模拟业务模型。每个测试必须在 `go test -json` 中存在准确包名、唯一的 package start、匹配的 run/pass 以及最终包级 pass。验证器参考现有 `scripts/verify_go_test_report.py` 的 phase/active-tests 合同：所有已开始的 child 都必须结束，父测试不能提前结束，重复 run/pass/start、包提前/重复终结、同名 pass 后再次 run 的尾截断一律拒绝；skip、缺失、失败、无效 JSON、超时和非零退出均阻断。测试使用既有临时 SQLite / 内存 SQLite 与合成 adapter 或 loopback HTTP。

**取舍：** 独立业务模拟器不能证明项目行为，因此排除；启动真实生产服务或部署违背本次授权，因此排除。现有真实组件测试加严格证据验证器可离线重复运行。O06/O07 正在变化，记录源码摘要和测试证据，不宣称最终整合通过。

## 实施步骤

1. 先写 runner 行为测试：零测试/skip/错包/子测试失败/超时/非零退出不能假绿，完整证据可接受；参数拒绝、环境隔离、报告真实性和指标来源有专属断言。运行并保存 RED 后才实现。
2. 实现固定场景清单、离线子进程环境、默认临时目录、命令超时与 JSON 验证。每次 fresh `-count=1`、`-tags sonic`、`-mod=readonly`。
3. 专属组件测试只观察现有生产组件：实际通知队列与精确 SQLite/journal 文件；缺失的服务常驻内存/趋势标为 unavailable。不把 runner 内存、整目录大小或 Go test 耗时冒充服务指标。
4. 运行专属测试和全部固定场景，记录命令、退出码、准确测试名、原始 JSON、源码摘要、measured/unavailable、失败定位。重复运行验证证据独立。
5. 补齐 72 小时与部署 7 日人工观察清单和本轮证据，不修改长期完成标记。现有产品测试失败只记录、不修其他线程。

## 测量与证明边界

- `measured`：只表示明确测试进程/组件和字段的真实观测或断言通过；保留来源测试名、单位、作用域、时间。
- `unavailable`：尚无可靠观测源；值为 null，不能填写 0 或 healthy。
- 每轮重启 `go test` 是重复回归，不是同一服务持续运行；即便累计达到 72 小时，也不能证明同一服务内存趋势或 O08 长期验收。
- 升级前后仅覆盖现有升级安全检查、恢复/重放与拒绝旧库覆盖的测试合同；没有切换两个正式二进制、真实迁移或回退。
- 断网只覆盖本地注入和 loopback 响应丢失/请求恢复；没有拔网、真实远端数据库或真实上游。

## 命令与验证记录

在仓库根目录执行，使用本机已安装的 Go 1.26.10 与已有 module cache；缓存缺依赖时明确失败，不下载。PowerShell 入口临时设置并恢复离线 Go 环境。

```powershell
.\scripts\o08-rehearsal.ps1 -List
.\scripts\o08-rehearsal.ps1 -SelfTest
.\scripts\o08-rehearsal.ps1 -Cycles 1 -TimeoutSeconds 900
.\scripts\o08-rehearsal.ps1 -Cycles 2 -TimeoutSeconds 900 -IntervalSeconds 1
```

`-List` 只列出固定场景/准确包名和测试名；没有 URL、DSN、现有 DB、部署、输出路径或 72h 验收参数。`Cycles` 是独立回归次数；`IntervalSeconds` 只是回归间隔。二者都不能变成同服务连续 72 小时证明。`TimeoutSeconds` 包含本机离线编译/静态检查与测试，冷缓存需要较长预算；超时失败保留，不能改记通过。

直接 Go 入口（先设置下列离线变量）：

```powershell
$env:GOPROXY='off'; $env:GOSUMDB='off'; $env:GOTOOLCHAIN='local'
$env:GOENV='off'; $env:GOWORK='off'; $env:GOFLAGS=''
go test -tags sonic -mod=readonly ./scripts/o08rehearsal -count=1 -v
go run -mod=readonly ./scripts/o08rehearsal -cycles 1 -timeout 15m
```

runner 将 `go.mod`、`go.sum`、`internal/`、runner 源码复制到新建系统临时目录，所有测试在该快照内执行。报告比较复制前源码/快照的 SHA-256，不一致就停止；结束后记录当前源码是否变化。不会复制 `.env`、`data/`、`.git/`、真实凭证、前端或其他工作目录。原始源码、总账和其他线程文件不写入。

子进程采用环境白名单，只继承基本系统/工具路径及本机 Go cache 位置；不传递 PIVOTFLOW、FUSION、SQLITE、代理、GOFLAGS、GOENV 等实际配置，使用临时 home/temp 和合成 master key 路径。强制 `GOPROXY=off/GOSUMDB=off/GOTOOLCHAIN=local/GOENV=off/GOWORK=off`、`-mod=readonly`、`-count=1`、串行包执行。只调用固定的本地组件测试；loopback 测试服务器属于隔离夹具。该入口没有部署或正式服务启动路径，也没有操作系统级全局防火墙；维护者更换测试清单时必须复核其夹具仍为本地隔离数据。

每次运行打印 `O08_REPORT=<系统临时目录>/report.json`，保留该目录，不自动删证据。结构包括：purpose=`runner_preparation_only`、真实起止时间/墙钟耗时、Go版本、源码/快照摘要、每场景边界、每命令参数/退出码/超时/准确 verified_tests、原始 `test.jsonl` 与 `stderr.txt` 路径。进行中的报告保持 unavailable；所有固定测试证据通过后才为 `preparation_verified`，仍有四个长期相关布尔值固定 false。任一失败时退出非零；不要只检查终端有没有 PASS。

| 场景 | 实际执行对象 | 可证明范围 |
| --- | --- | --- |
| sampling_checkin | IntervalBalance/DailyBalance 调度、R07 手动签到与当天计划 | 同槽一次、失败不补零、签到当天不重复 |
| credential_expiry | CredentialLifecycleHourly 及 bounds/rate-limit | 合成 Sub2API 的到期、一次轮换、expired/rate_limited 分类 |
| cancellation | SiteTaskOutcome 及 R07 CancelAfterPOST | 排队取消记当天结果，已发送未知不重试，已知成功保留 |
| offline_recovery | RefreshAccount timeout 及 R07 RealHTTPResponseTimeout | 幂等 GET 恢复有界，未确认 POST 仅发送一次 |
| storage_recovery | R07 KnownResult/LostCommit/ScheduledBalanceWriteFailure、accounting journal | 真实 SQLite 写故障、重开、只补 SQL、不重发上游 |
| slow_notification | O02 慢通知/有界队列/失败 | 慢通道不持业务/配置锁，饱和丢弃及失败可定位 |
| upgrade_before_after | O07 UpgradeReadiness、SQL ReceiptSurvivesReopen | schema/备份/升级后新调用/轮换阻断，回执重开去重；未升级二进制 |
| event_idempotency | SQL Duplicate/Conflict/ConcurrentReplay | 真实结算回执、双计拒绝与并发幂等 |
| component_observations | O08 专属 app/storage 观测 | 真实通知队列快照、具体 DB/WAL/SHM 字节、真实结算重开重放数值 |

### 本轮已取得的准备证据（2026-12-11）

- `scripts/o08rehearsal/logs/01-red.txt`：先写测试，缺失接口导致退出 1；随后最小接口壳下的 `02-behavior-red.txt` 实际触发行为断言失败（零测试/skip/错包/失败/环境继承/假测量/参数/源码摘要），再实现至 `03-green.txt`。
- 收紧 JSON 生命周期合同前，`05-phase-red.txt` 实际复现 11 类误接受：未完成 child、重复 run、package 提前 pass、重复 package pass、pass 后再次 run 尾截断、重复 start、缺 start、包结束后 run、重复测试 pass、child 无活动 parent、build-fail。修复后的 `06-phase-green.txt` 全部通过，完整 child 与 pause/cont 正向场景也通过。
- `09-final-selftest.txt`：最终 runner 自测 **12 个顶层测试通过**，其中包含 21 个负向协议子场景；无安装或联网。PowerShell `-SelfTest` 实际入口退出 0。
- 首次命令 `.\scripts\o08-rehearsal.ps1 -Cycles 2` 使用每命令 300 秒预算，总墙钟 **786.303 秒**，整体退出 **1**。cycle 1 的 `sampling_checkin` 冷编译/检查阶段超时（0 个 verified_tests），保持 unavailable；其余 8 场景 measured。cycle 2 的 **9/9 场景、12/12 条命令、27/27 个准确顶层测试** measured。首次超时原因与资源竞争可能相关，没有据此修改产品或宣称产品故障已修复。
- 首次两轮报告/原始 JSON/stderr：`scripts/o08rehearsal/logs/first-two-cycles/`。报告 `source_changed_during_run=true`：初次快照之后继续完善了 runner 验证器及并行线程可能更新源码；该报告只绑定其 `snapshot_sha256=98f9b957f24b7232fab303337f7c6164be0ad6ed14fb20d9c40ae36b5dbfdc3d`，不冒充最终源码验收。
- `go vet -tags sonic -mod=readonly ./scripts/o08rehearsal` 退出 0；4 个新增 Go 文件 `gofmt -l` 无输出；PowerShell AST 解析 0 错误。未运行跨线程全量 Go/console 验收，也未修无关产品。

最终独立完整轮 `.\scripts\o08-rehearsal.ps1 -Cycles 1 -TimeoutSeconds 600` **退出 0**，墙钟 **223.548 秒**，状态 `preparation_verified`。**9/9 场景、12/12 条命令、27/27 个指定顶层测试通过**，原始 JSON 共 41 个带测试名的 pass 事件（包含子测试）。这次结果不覆盖首次 unavailable。

随后逐个执行仓库既有验证器，独立复核 **27/27 通过、0 失败**：

```powershell
python -B scripts/verify_go_test_report.py <对应test.jsonl> --package <准确包名> --require-test <指定测试名>
```

归档索引：

- 最终结构化报告保存在本地 `scripts/o08rehearsal/logs/final-run/report.json`。
- 最终 stdout：`scripts/o08rehearsal/logs/10-final-rehearsal.txt`；报告与逐场景原始 JSON/stderr：`scripts/o08rehearsal/logs/final-run/`。
- 既有验证器逐项输出：`scripts/o08rehearsal/logs/12-independent-json-verification.jsonl`；汇总：`scripts/o08rehearsal/logs/13-verification-summary.json`。
- 报告中的原始路径仍指向保留的系统临时运行目录；仓库归档按 `cycle-001/<scenario>/check-<序号>/test.jsonl` 与 `stderr.txt` 保留同一证据，不复制整个源码快照或数据库进入仓库。

最终固定快照摘要为 `9860cb4e9dcb0f384c0b306000a73dd9157807ff3f3333210dd6dc5cf969e01d`，与复制前源码摘要相同。结束时工作树摘要为 `6919ee7792f11bf3c213b5df8161b0cd28cd1a590e6bbcb9c00719142c8d87ab`，报告如实保存 `source_changed_during_run=true`。这证明本轮核验对象是固定快照，不能据此宣称当前混合工作树已通过全量整合。本轮源码编辑已结束，最后只追加本文与专属运行日志。

最终观测均注明时间/单位/来源测试和 `isolated_*_component_snapshot` 作用域：

| 项目 | 状态与实际观测 | 边界 |
| --- | --- | --- |
| 通知队列 | measured：queued=1、capacity=1、active=1、dropped=4 | 隔离真实 worker 压力快照，不是长期队列趋势 |
| 数据库磁盘 | measured：primary=634880 B，primary WAL=4152 B，primary SHM=32768 B；billing journal=4096 B，WAL=45352 B，SHM=32768 B | 逐文件实测，不是整个目录大小，也没有测实际卷剩余空间或耗尽 |
| 事件幂等 | measured：success_count=1、cost_used_microusd=200000、prompt_tokens_total=11、journal_pending=0、conflict_rejected=true | 真实 SQL/receipt 重开后重放同一事件，合成账目 |
| 同服务内存 | unavailable，value=null | 无常驻服务 PID/RSS/heap 数据源，禁止使用 runner 或测试进程内存替代 |
| 同服务长期趋势/72h/部署7日 | 未执行，报告四个长期相关标记均 false | 重启 Go test 的多轮回归不证明同服务持续运行 |

专属观测文件为 `internal/app/o08_rehearsal_observation_test.go`、`internal/storage/o08_rehearsal_observation_test.go`，均要求 `o08rehearsal` build tag；默认产品测试不自动带入。它们复用真实 Server 通知 worker/运行快照、`CreateSQLiteStore`、`SQLStore.ApplyTokenSettlement` 与真实 `accounting.Journal`，不另造业务模型。队列输出来自 `Server.collectRuntimeMetrics.notifications`，磁盘输出逐个 `os.Stat` 主库/journal/WAL/SHM，账目输出来自真实重开后回执重放及冲突拒绝。缺失文件为 unavailable/null，不能把“文件不存在”推断为实测 0 字节。

自审按源码/测试/文档逐项核对；本轮没有独立审查代理。外部连接边界是已审固定测试清单与干净环境，不是额外安装的网络沙箱。长期服务内存、趋势、真实磁盘故障、部署、两个正式版本间升级和完整恢复集切换均不在本次证明范围内。

## 后续 72 小时合成持续记录（本轮不执行）

使用单个固定构建的隔离服务实例、独立合成上游和临时 SQLite 恢复集，记录构建摘要、配置摘要、启动时间和进程身份；重启必须切分连续段，不能拼接为同进程趋势。首次取得真实服务 PID/启动时间后再采样进程 RSS/working set、Go heap、goroutine；未接入时保持 unavailable。

按真实墙钟至少 72 小时持续记录：每分钟采样真实运行队列（queued/buffered/capacity/dropped）、journal pending/最老年龄；逐个记录主库、journal、WAL、SHM 文件字节及所在卷剩余空间，不统计整仓库或日志目录冒充数据库。小时采样/跨日签到保留 scheduled/collected 时间、账号覆盖与失败原因，不能补造停机历史。

逐项注入/解除：凭证到期与续期失败分类、发送前/发送后取消、合成断网及请求恢复、存储故障与已知结果只补存、慢通知与队列饱和、升级前只读备份/升级后新调用及轮换阻断旧库覆盖。事件 ID、回执、金额、签到 POST 次数逐项核对。异常关联时间、场景、来源测试/请求身份、恢复耗时与恢复后 pending；任何缺口均单列。不要为了演练耗尽真实磁盘。

完成后人工核对：连续时间/采样缺口、同服务内存趋势、精确数据库磁盘趋势、队列有界与排空、采样事实、续期分类、请求恢复、账目与签到幂等、异常可定位。runner 的短测通过只说明准备就绪，不能代替上述持续证据。

## 经授权部署的 7 日观察清单（未执行、未授权）

| 日期 | 所需证据 | 本轮状态 |
| --- | --- | --- |
| D0 | 明确授权、实例/版本/摘要、脱敏拓扑、回退边界、一致恢复集 | unavailable |
| D1 | 基线/首日采样/未知与失败不变成 0 | unavailable |
| D2 | 跨日采样和签到计划、账号覆盖、POST 去重 | unavailable |
| D3 | 到期/续期失败分类、一次性凭证不盲重兑 | unavailable |
| D4 | 取消/断网恢复、已发送未知结果不自动重发 | unavailable |
| D5 | 存储恢复、journal/回执/账目幂等、真实 RPO/RTO | unavailable |
| D6 | 慢通知/队列压力、精确内存和数据库磁盘趋势 | unavailable |
| D7 | 升级前后观察、轮换/新调用阻断旧备份覆盖、缺口复核 | unavailable |

以上为待执行清单，不是执行生产动作的命令或授权。
