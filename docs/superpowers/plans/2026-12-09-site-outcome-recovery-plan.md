# R07 · 站点结果持久恢复实施计划

**目标：** 主库记录失败不误报成功；已知余额/签到结果通过独立耐久账本恢复，签到POST不会因超时、取消或重启盲目重放。

**设计依据：** [R07设计](../specs/2026-12-09-site-outcome-recovery-design.md)与总纲R07/F06。R06已提交`e7ad263`，主线8/40。当前任务仅R07；R08预算、R09现场诊断、团队/阶段5暂缓。

**状态（2026-12-10）：** 本地实现、目标测试、跨包全量Go测试、最终二进制浏览器和SQLite/journal恢复矩阵均已完成并通过。R07按个人体验主线完成，累计9/40。

**已授权决策：** 持久副账本与主库业务事务分离；主库回放receipt幂等。超时或响应丢失按未知处理。只有用户明确核对后才能决定未知签到下一步。

**最终范围采用补充实现约束：** 在保持明确sidecar方案的同时，尽可能将 attempt/run/account/snapshot/task/receipt 的业务写归并到主库一个事务；事务中`receipt(event_id,event_hash)`与所有业务副作用一同提交。sidecar只承载已知payload，成功receipt读取后ack。签到结果分成checkin fact和optional balance observation两个稳定事件，确保余额后读失败不丢签到。Sidecar完全不可写且进程退出时只留下in_flight，重启转unknown，不编造“可恢复已知结果”。

未知状态UI先实现只读解释、上游状态复核和“标记上游已签到”本地决策；“确认未签到并重试”只有在设计审查及每账号每日唯一人工授权事件落库后开放。当前不得自动重发，也不得用无效幂等保证的HTTP retry middleware重复POST。若没有上游签名、状态接口或明确身份，不能断言人工决策能消除重复风险；控制台需提示该边界。

**预计触及：**
- `internal/site/outcome/`：不可变balance/checkin事件、SQLite严格同步journal、open/path validation/replay/ack/readiness。
- `internal/model/site.go`：receipt/attempt phase/unknown decision状态；不把凭证放事件。
- `internal/storage/site_store.go`、`internal/storage/store.go`、`internal/storage/sql/site.go`、`internal/storage/hybrid_site.go`、`internal/storage/schema/tables.go`、`internal/storage/migrate.go`：Apply/receipt/unknown transition并单事务；恢复时设置未知；receipt保留/清理策略。
- `internal/app/site_control.go`、`site_scheduler.go`、`site_task_queue.go`、`server.go`、`main.go`：启动顺序、journal准入/恢复worker、签到发送前标记、不可重试超时、只对已知事件补存、任务状态/error代码。
- `internal/app/admin_sites.go`和Checkins UI/任务结果UI：脱敏未知状态与显式人工确认；任务不误报success。
- `scripts/`、`Makefile`、开发/用户文档：loopback合成恢复矩阵与运行说明。

**固定RED与先行命令：**
1. 新建 `site_outcome_recovery_test.go` 的RED：在一次性上游完成后分别故障注入 attempt、run、account、balance snapshot、task writes；断言全任务不成功，运行时POST计数为1。已运行 `go test -tags sonic ./internal/app -run '^TestR07' -count=1`，初轮7项行为RED，任务写失败子例原本即投影unknown而非误报success。扩展后12项行为RED包括真实loopback超时、取消、手动后调度和余额GET前尚未保存签到；权威输出 `r07-expanded-red-corrected.log`。
2. RED未知副作用：实际httptest server收到POST后等待超过现有HTTP期限再断连；当前实现不得同一run重试。复现进程重启时 in_flight 不重复POST；确保断言记录 task/attempt 的真实当前状态。
3. RED durable-known结果：ledger append后注入主库事务失败，关停/重开主库与ledger，只重放该event，业务行最终一致且POST仍一次。
4. RED cancel/write-ack ambiguity/manual-vs-scheduler concurrent race；逐个观察确切失败。

**实施顺序：**
- Task 1（只测试，RED）：**行为复现已记录**，12项实际失败及task-write未知基线。后续存储API实现先行RED：commit/ack loss、真实SQLite各表trigger回滚、scheduler/manual并发、启动恢复先于调度。
- Task 2（本地日志，进行中）：已观察新接口缺失RED并实现首轮6组/15例GREEN；继续连接重建、并发、路径与健康边界。实现严格权限/WAL+FULL、稳定ID、immutable payload、重复append、冲突、pending、ack、reopen/故障边界。
- Task 3（事务apply与receipt）：先写SQL trigger/commit failure tests RED；实现ApplySiteOutcome在同一事务插receipt/写attempt/run/account/snapshot/task，主库读receipt做ambiguous ack recovery；Hybrid委托primary。
- Task 4（协调路径）：启动回放发生在scheduler启动前；准备/发送中/未知状态清楚；结果返回立即journal；刷新结果可重放；新增task/dialog UI用于明确核对后的未知解决；正常与失败都保留观测值。
- Task 5（运行与迁移）：真实临时SQLite回放、服务重启、两个触发并发、schedule/manual、取消、旧running→unknown、新闻件无旧行、备份路径校验。
- Task 6（最终矩阵与交付）：全Go/console/auth/type/build/lint、loopback浏览器、本地真实binary SQLite。每一步单独test-first并保留RED。
- Task 7（独立审查）：新reviewer审查task/result/claim transaction与错误分类；Critical/Important逐项RED→GREEN并全量复测，再提交并更新总纲完成率。

## 最终验收记录（2026-12-10）

- 完成声明回放在持久化决策存在但journal事件缺失的崩溃窗口：从primary恢复稳定event ID，按原payload结算任务，不调用上游，重启重复执行幂等。
- 关停最终器在journal `Check`/`Count`永久失败时以明确错误结束并释放资源；volatile候选仍会重试到可持久状态。
- 旧owner在prepared takeover后延迟送达，不能结算当前generation或触发第二次POST。
- `go test -tags sonic ./internal/app -count=1 -failfast -json`通过；R07 app/storage/provider子集、`go vet -tags sonic ./...`、console `npm run typecheck`、638/638 `npm test`、`npm run build`通过。跨包`go test -tags sonic -p 1 ./... -count=1 -failfast -json`最终复验通过：42个包启动、6069个测试通过、0失败，证据`.superpowers/sdd/2026-12-09-site-outcome-recovery-plan/full-suite-serial-reverify.json`。
- 最终重建二进制与控制台，在临时SQLite/journal上以Playwright真实浏览器跑完`r07-browser-e2e.py`：今日与历史未知签到均安全结算，390px/暗色/对话框/取消/迟到响应通过；证据见`.superpowers/sdd/2026-12-09-site-outcome-recovery-plan/browser-smoke-final-code/`。
- 同一真实二进制与SQLite上模拟“决策已持久化、receipt与journal事件丢失”的重启恢复：任务由unknown恢复为success，receipt与journal事件补齐，服务日志无错误；证据见同目录`server.err.log`及数据库状态。
- `go test -race`需要CGO，本机无gcc，记录为环境限制；真实站点、真实部署和72小时/7日运行未在本项声称完成。

**约束：** 不调用真实站点/签到；只用合成adapter/server、临时主库和隔离journal。恢复不得触发第二次POST。journal不可写时仅暂停站点控制操作，不误报数据面状态为全站故障。若存储完全丢失，则将发送中标记为unknown并要求核对，不能捏造结果。

**环境矩阵：** SQLite真实集成每次执行；MySQL/Postgres仅当对应test DB存在时测，缺少留作明确待验证； race按CGO可用性记录；合成浏览器输出隔离。短测与现场/72小时/7日分别报告。


## 实现接口与保留决策（2026-12-09）

- `model.SiteOutcome.Payload() ([]byte,string,error)` 固定无凭证JSON及SHA256；`Validate()`在append与主库apply均执行。
- `outcome.Open(path string) (*Journal,error)`；`Append(ctx,event)`、`Pending(ctx,limit)`、`Ack(ctx,event)`（必须同hash）、`Check(ctx)`、`Count(ctx)`、`Close()`。
- acknowledged事件清除payload但保留ID/hash；主库receipt本版永久保留，无自动清理；与未确认账本共同定义幂等边界。主库备份回退而journal已ack时不承诺自动补回，恢复需共同一致的checkpoint，见后续运维说明。
- 主库事务API `ApplySiteOutcome(ctx, model.SiteOutcome) error` 与 `GetSiteOutcomeReceipt(ctx,id)` 必须直读primary。后续事件扩展checkin/sample均各有test-first证据。
