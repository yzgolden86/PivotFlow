# R07 · 站点余额与签到结果可靠保存

日期：2026-12-09。依照个人体验总纲 R07/F06；R06 已本地提交 `e7ad26383e53eb1a6067cffb7b532641cf961c5c`，主线为8/40。用户授权阶段0–4逐项推进；本设计只含R07，不含预算R08、现场诊断R09或团队/阶段5。

## 目标

个人管理界面和异步任务只在本地主业务记录得到确认后报告完成。远端余额快照、签到尝试、签到运行、账号汇总、日历史及对应任务之间保持一致。已知结果在SQLite/MySQL/PostgreSQL主库暂时无法写入时可在独立本地账本中恢复；重放只补存相同结果，不再次签到。

若签到调用已发出而远端结果未确认，状态必须保持“结果未知”，不自动重发。取消请求不会撤销已经返回或已经记入耐久账本的结果。用户可以看到任务下一步；只有在核对上游并确认后，才可明确处理未决签到。

## 已确认的现状

`site_control.go` 在刷新余额成功后忽略 `UpdateSiteAccount` 错误、将日余额历史写入仅日志的尽力路径，随后成功结束任务。签到写 `CheckinAttempt`、`CheckinRun`、账号状态为独立操作且忽略写错误，之后任务同样成功。签到POST还会对普通传输错误在同一任务内再调用最多两次。签到attempt在网络POST前写成 `running`，而调度器将无结束时间的 `running` 行视为可立即重试，因此进程在请求发出后退出可能造成重复签到。

Token结算账本已经提供了独立SQLite WAL/FULL同步、幂等event ID、主库事务后ack和启动恢复的实现范式。R07不把余额/签到事件塞进Token计费表或可丢日志队列。

## 方法选项与选定方案

1. **只把相关SQL写入一个主库事务。** 能消除账号、attempt、run和task局部不一致，但主库不可写时没有持久的已知副作用载体，重启无法补存。
2. **扩展Token结算账本成为任意业务事件总线。** 可避免新基础设施，但把站点结果生命周期混入Token财务回执；清理、权限和恢复语义不同，长期更难维护。
3. **建立独立、严格同步的站点结果SQLite账本，主库用一个事务幂等应用事件。** 本地账本先保存不可变已知结果，主库事务写业务行和receipt，成功后才ack。主库离线时账本留存，重启先回放，回放未完成之前不启动自动签到。此方案增加一个小型域账本，但独立性清楚，最符合R07“不误报、可恢复、不重放”合同。

采用方案3，沿用现有SQLite journal的路径保护、0600权限、WAL/FULL同步、重复ID同payload幂等/不同payload冲突和有界读页；复用结构与模式，不复制Token业务逻辑。

## 结果合同

### 刷新余额

一次成功上游读取形成不可变Observation事件，包含稳定ID、账号/站点、远端观测时间、余额、币种、账号状态补丁、日历史快照和task结果。不含凭证、原始请求体或完整私有URL。事件先进入站点账本；随后主库原子写当前余额、日快照、task终态和receipt。受影响写任一步骤失败均回滚主库事务，账本保留同一结果稍后重试。结果未知/未读取不写0、不更新成功时间。

### 签到

每次操作在准备行写成 `prepared`。在每次签到POST之前，将同一attempt durable条件转换为 `in_flight`；若该转换未确认就绝不发送POST。普通非幂等错误不在一个调用内再次POST。明确远端响应先写入不可变事件账本，再事务更新attempt、run、账号的签到状态、task和receipt。

已知签到结果与随后可选的余额GET拆成有序阶段：先把签到事实可靠应用，之后余额观察单独成事件。因此取消或余额读取失败不能抹掉已完成签到。只有余额写也确认后，完整“签到并更新余额”任务才成功；如果签到事实已保存但余额读取失败，可标成清楚的部分成功并保留已知签到结果。

账本中已有待保存事件时恢复只重放相同ID/相同JSON；主库receipt与事件hash在同一事务提交，用于核实提交确认丢失。receipt已相同则安全ack；ID相同hash不同为冲突且停止。

### 重启时的请求状态

启动顺序：打开并检查站点账本 → 将所有已知pending事件应用主库并ack → 将无durable结果的旧 `running`/`in_flight` attempts 保守置为 `unknown`、结束run/task → 再启动NewServer中的自动调度循环。已知账本重放不调用上游。`prepared` 可安全重试；`in_flight`/`unknown` 不可自动重试。老版本无发送边界的 `running` 同样按未知处理。

未知状态给操作人明确的安全下一步，包含刷新状态、核对上游以及一项显式确认动作。确认“已签到”只本地封账；确认“未签到并再次尝试”需单独、明确地接受重复风险，写入人工决策记录后才能创建新的attempt。任何页面打开、任务刷新或自动schedule不得隐式作此决定。

### 账本本身不可写

在签到POST发生后若本地账本写失败，立即保留进程内不可变候选、阻止本进程再次签到、返回“结果已知待保存/无法确认保存”而不报成功，有限间隔重试同一账本append。若进程在账本确认前退出，durable `in_flight`会阻止重放，任务转为未知，绝不声称可恢复未知内容。站点写任务以账本健康作为准入条件；其余网关路由不受影响。

## 存储边界

新增 `internal/site/outcome` 事件模型/独立SQLite journal；新增SiteStore原子Apply与receipt方法。SQLite/MySQL/PostgreSQL都在主库事务中执行同一结果，不依赖Hybrid本地replica；Hybrid必须直接委托主库并在提交确认不明时用primary receipt读回。event payload只含合成之外真实所需字段，并校验稳定ID、日期、有限金额、有效币种和合法终态。账本不可从HTTP直接读取；错误响应只用固定状态码。

同步事件用站点/attempt/task ID及结果kind构造稳定event ID；balance observations以数据库生成的观测ID在读取前创建request identity。账本保留未ack事件直到主库事务确认，receipt保存应用hash和时间并按恢复审计保留；receipt清理时间必须不短于相应pending/事件恢复保留策略，不与签到历史先行删除。

独立journal默认 `data/site-outcomes.db`，允许用 `PIVOTFLOW_SITE_OUTCOME_JOURNAL_PATH` 覆盖，必须为持久filesystem路径，不能与主库/SQLite replica同文件。主数据库与journal的共同备份恢复时点在文档里明确；journal丢失时旧 `in_flight`只可标unknown，不推断签到成功或重放。

## 验收

- RED固定：余额读取成功后account写失败仍报告success；attempt/run/account/task逐项写失败仍报success；超过1秒的签到POST timeout触发同一运行的第二POST；重启遗留running自动再签到；取消与已知结果竞争后丢失成功记录。
- GREEN：每个业务行写失败都回滚本地主库事务并保留event；恢复只应用一次并只POST一次；attempt/run/account/snapshot/task全部写在同一事务；提交ack丢失用同hash receipt读取；不同hash冲突拒绝。
- 签到状态：POST发出前失败绝不POST；POST timeout一次且进入unknown；安全拒绝可按节奏重试；known success/known already checked settle；恢复后同day不再POST；老 `running`不自动重放；显式用户决策前无新POST。
- 正常、失败、取消、迟到响应、并发schedule/manual、写失败、commit确认丢失、数据库重开、journal重开、重启恢复、旧schema、任务详情、无余额/零余额/不同币种均覆盖。
- 合成HTTP浏览器和真实本地二进制/SQLite分别过关；真实DB、race、部署和长期观察逐栏记录，不冒充通过。

## 2026-12-10 最终补充：持久化决策的事件补偿

人工核对先写`site_checkin_decisions`，再写站点journal。若进程在两步之间结束，primary中存在一条已授权决策，却没有对应`decision:<attempt_id>:<attempt_no>:<source>`事件。启动时必须在journal重放后、未知恢复前列出没有receipt的决策，从attempt/run/task快照重建同一稳定事件并写入journal；该路径只执行本地SQL，绝不调用provider。重复启动由receipt与journal ACK保证幂等。

关停最终器必须把journal `Check`/`Count`永久失败记录为明确错误，不能无限重试或声称优雅关闭；只有volatile候选存在时才等待可持久写入。旧owner在prepared takeover后失去`MarkSiteCheckinSent`权利，迟到结果不得改写当前generation的任务。

## 暂不改变

不做渠道日预算R08；不做现场余额诊断/真实部署观察R09；不重构普通日志/Token billing；不保证第三方签到幂等，也不声称网关能推断已超时上游请求的真实状态。生产部署、推送、发版和真实站点调用均不在当前授权中。
