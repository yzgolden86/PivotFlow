# PivotFlow 后端产品完整性审查

审查日期：2026-12-07，Asia/Shanghai。仓库：`E:/Dev/tools/api/PivotFlow`。审查前后 HEAD 均为 `5b994f248d6551f17f09e373b3d0a5e41bd2a32d`（用户指定的 v0.6.6 基线）。跟踪文件工作区干净。

范围仅限后端功能、路由与账号/凭证生命周期、记账与余额语义、缓存、可靠性及运维。证据来自当前源代码、文档和测试源码；本轮没有运行测试、构建、浏览器或应用，没有读取业务数据库、配置秘密或访问真实上游，没有派生子代理。既有验证记录只作为历史背景，不作为本轮通过证明。唯一写入为本文件。

总体判断：个人站点管理和多协议代理的主要业务链已经贯通；可靠结算、模型统一映射、站点投影、凭证轮换和余额覆盖语义都有实质实现及针对性测试。下一步优先补齐异常持久化路径的一致性，再考虑账单对账和更广的缓存能力。以下 1–4 是源码可确认的缺陷机制，实际触发条件及部署影响未做运行复现；5–8 是明确的设计边界或运维扩展需求，不计为已有功能失效。没有建立 Critical 级问题。

## 1. 高：渠道 OAuth 轮换未采用站点账号已经具备的持久恢复机制

- **分类/影响：** 可靠性缺陷。Codex/Antigravity 渠道在刷新成功、后续步骤失败时可能丢失新凭证；使用一次性或轮换 Refresh Token 的供应商可能因此要求用户重新授权。刷新与人工导入并发还可能以旧代结果覆盖新凭证。
- **已观察事实：** [codex_credentials.go:75](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/codex_credentials.go#L75) 只通过进程内 singleflight 合并同渠道刷新；`:96` 先向上游刷新，`:108` 保存失败直接返回，新结果直到 `:125` 才进入缓存。其间模型更新 `:118` 失败也会跳过缓存更新。[antigravity_credentials.go:91](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/antigravity_credentials.go#L91) 刷新后先执行 metadata 完成操作（`:101`），之后才在 `:111` 保存。两者调用的 [config.go:465](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/config.go#L465) 仅按渠道 ID 和认证类型更新，没有预期凭证版本条件。
- **事实/风险边界：** 存储失败后不保留新结果、无跨实例刷新 claim/CAS 是代码事实；上游是否立即废弃旧令牌及是否发生人工编辑竞争取决于供应商和时序，未请求上游验证。不能把这项归到已修复的 Sub2API 站点凭证上。
- **测试证据范围：** [admin_codex_auth_test.go:1653](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_codex_auth_test.go#L1653) 验证同一 manager 的 16 个并发正常刷新及保存；不证明丢失响应、写失败、多个 manager 或人工替换竞争安全。本轮仅阅读。
- **改进：** 将渠道 OAuth 纳入同类持久 exchange claim、加密 pending 结果与凭证版本 CAS；已返回的轮换结果先保存，再处理模型/metadata；已知结果只重试落库，未知结果进入可见恢复状态。
- **验收：** 合成一次性刷新服务下，覆盖刷新成功后 DB 失败、metadata/模型更新失败、提交确认丢失、服务重建、两个 manager 并发及人工替换。每个旧 generation 最多兑换一次，新人工凭证不被覆盖，可恢复结果在重建后保存；未知结果不能盲目重放。

## 2. 高：每日渠道预算会因日志缺失或启动读取失败而低估历史消费

- **分类/影响：** 预算可靠性缺陷。已用到上限的渠道在重启后可能重新获得额度；这是已发生费用丢失，与正常并发下完成后计费的软限额不同。
- **已观察事实：** [cost_cache.go:17](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/cost_cache.go#L17) 初始化空金额表；[server.go:645](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/server.go#L645) 启动加载失败只打印警告，没有阻止预算渠道准入或安排该加载的重试。[metrics.go:991](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/metrics.go#L991) 从 `logs` 汇总每日渠道消费；[log_service.go:253](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/log_service.go#L253) 队列满丢记录，`:216` 记录批次最终写失败后结束。[route_selection.go:77](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/route_selection.go#L77) 将缺失 map 项当作零消费进行比较。
- **事实/风险边界：** 当前进程仍在 [server.go:1379](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/server.go#L1379) 入日志队列前累加费用；所以不声称日志丢失立即绕过当前进程限额。问题发生在恢复历史时，或启动成本读取失败时。Token 持久结算的幂等修复不等于渠道预算得到恢复。
- **改进：** 为渠道每日费用维护独立于可丢弃日志的持久计数/结算事件；加载失败显式标记预算未知，对设限渠道暂停准入并有界恢复。保留现有“完成后计费”定义。
- **验收：** 注入日志队列饱和、批次失败、启动聚合超时并重建服务；设限渠道不得把已结算消费重置为零。未设限渠道可继续按明确降级策略工作；恢复不得重复累加。

## 3. 高：普通余额刷新与签到终态会忽略业务记录写入失败

- **分类/影响：** 结果一致性缺陷。用户可能看到维护任务成功，但账号余额、签到记录或奖励详情仍是旧状态；重启后缺少已发生上游动作的可靠结果。
- **已观察事实：** [site_control.go:1117](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_control.go#L1117) 写普通余额快照后，`:1118` 忽略 `UpdateSiteAccount` 错误，`:1120` 设置任务成功；[site_control.go:1719](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_control.go#L1719) 快照失败只打印日志、不返回调用方。签到的 [site_control.go:2061](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_control.go#L2061) 连续忽略 attempt、run、account 三次更新错误，`:2070` 检查的是此前操作错误，`:2074` 可继续写 success。
- **事实/风险边界：** 需要至少一个业务写失败、而终态任务写成功等条件才能出现“成功但结果未保存”。如果全部存储写都失败，现有孤立任务会显示 unknown；本项不重复报告该已修复路径。也不声称上游签到未发生，或所有 Provider 必然重复签到。独立小时采样与部分覆盖修复不属于本项。
- **测试证据范围：** [site_task_outcome_test.go:20](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_task_outcome_test.go#L20) 与 `:52` 覆盖取消后保留已知成功；这不能代替终态存储故障验证。
- **改进：** 明确区分“上游动作成功”和“结果已持久化”；原子保存相关本地记录或使用可重试的结果事件，写失败返回部分完成/保存待确认，重试仅补存结果。
- **验收：** 分别注入余额快照、账号、签到 attempt/run 更新失败及未知提交；不得返回无警示的全部成功。修复存储后同一结果可恢复，不能因补存而重发签到 POST。

## 4. 中：通知发送占用维护任务，慢通知会形成跨站点等待

- **分类/影响：** 运维延迟缺陷。低余额或签到失败通知目的地缓慢时，余额刷新/签到任务不能及时结束，其他站点任务及通知配置操作也可能排队。
- **已观察事实：** [site_control.go:1119](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_control.go#L1119) 在设置终态前同步调用通知；签到同样见 `:2065`、`:2068`。[admin_webhook.go:353](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_webhook.go#L353) 在整个发送过程持有 `webhookMu`，`:369` 获取锁之后才开始 20 秒发送预算；等待锁本身不可通过任务 context 取消。配置更新也使用该锁（`:172`）。[site_task_queue.go:255](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_task_queue.go#L255) 的维护资源释放要等整个调用结束。
- **事实/风险边界：** 发送失败不会撤回已读取的余额，也不直接阻塞代理数据面；确定的问题是同步等待和锁竞争。具体延迟取决于目的地响应及并发量；未发送通知或测量延迟。
- **改进：** 将通知放入有界独立投递队列；维护任务在本地结果持久化后结束。锁只保护配置/去重状态更新，发送使用不可变快照；必要时持久化投递记录。
- **验收：** 合成慢目的地耗尽发送超时期间，跨站点维护仍能完成，配置读取/更新不等待网络发送；投递队列满和失败有可见计数，去重行为保持正确。

## 5. 中：混合存储的日志/请求历史复制没有自动补齐保证

- **分类/影响：** 明确设计边界，非新回归。只备份主库或丢失本地 SQLite 时，可能缺失已经服务过的请求历史；恢复后的“再次复制成功”不能证明旧缺口已补齐。
- **已观察事实：** [hybrid_store.go:1008](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/hybrid_store.go#L1008) 先写 SQLite，再入内存复制队列；`:281` 复制失败只记日志，`:295` 队列满立即返回失败，`:305` 计为丢弃。[runtime-health.md:57](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/runtime-health.md#L57) 已明确“不自动补发”。这与 [hybrid_store.go:1217](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/hybrid_store.go#L1217) 的可重试 Token 结算路径不同。
- **事实/风险边界：** 主库缺口不意味着本地历史或 Token 结算必然丢失；风险是备份/恢复完整性和跨节点查询不一致。当前文档已诚实披露。
- **改进：** 如果产品需要可靠历史备份，增加持久复制游标或 outbox、幂等回填及“最早未复制记录”观察；否则继续把本地库列为必备恢复集。
- **验收：** 主库断开超过队列容量、服务重启、主库恢复后，支持断点补齐并按请求身份核对无缺失/重复；历史保留期到达时不能静默丢弃尚未复制的数据。

## 6. 中：结算持久状态缺少容量治理，长故障后的恢复依赖人工运维

- **分类/影响：** 运维扩展边界。高请求量长期运行会持续扩大回执表；主库长时间不可用时 pending journal 持续增长，最终可能耗尽本地盘。大积压还可能超过启动恢复时间预算。
- **已观察事实：** [token_settlement.go:117](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/token_settlement.go#L117) 为每笔结算插入回执；[reliability.md:27](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/reliability.md#L27) 明确无自动裁剪且直接删除有重放风险。[billing_service.go:169](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/billing_service.go#L169) 将完成事件持续写 journal；`:397` 准入检查 blocked/closing，没有 pending 数量、字节或年龄阈值；`:144` 启动恢复总预算 30 秒，失败则拒绝启动。
- **事实/风险边界：** 这是保护幂等性与启动账目一致性的有意选择；没有检查实际盘大小或宣称现有部署已耗尽。journal 的读取批量上限不等于总容量上限。
- **改进：** 增加 journal 字节/剩余盘空间/积压年龄阈值和提前降载，提供仅恢复模式；制定与备份代际、重放水位绑定的回执归档方案，不能仅按日期删除去重记录。
- **验收：** 用合成大积压与小磁盘预算验证在写盘失败前停止新工作；已接纳调用仍可保存。离线恢复可分批推进，重启/旧备份重放仍保持同一事件只结算一次。

## 7. 中：资产、估算费用与硬预算尚未形成财务闭环

- **分类/影响：** 已公开的产品边界，不是金额计算已证实错误。适合个人观察与软额度管理，不能直接作为供应商对账、收入/支出拆分或严格预付费钱包。
- **已观察事实：** [cost_summary.go:127](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/cost_summary.go#L127) 固定返回 `not_reconciled`；[cost-semantics.md:135](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/cost-semantics.md#L135) 明确没有上游逐请求账单身份、币种/权限接口及确认入口。[daily-balance-history.md:31](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/daily-balance-history.md#L31) 规定余额净变动包含签到、充值、消费和调整，不能拆分实际收支。[proxy_handler.go:631](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/proxy_handler.go#L631) 说明额度预检与完成后记账的并发窗口；[reliability.md:13](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/reliability.md#L13) 明确不是跨实例钱包。
- **事实/风险边界：** 当前已区分未知、部分估算、本地免费和真实零值，余额也有覆盖率/旧成功时间；不再把“部分账号失败隐藏全部变化”等已修复问题列为开放项。并发超额属于当前软限额合同，区别于第 2 项恢复丢失。
- **改进：** 先提供按供应商、币种、请求/账单身份导入和匹配的可审计对账层；有需要再单独定义可配置的预算预留/释放和多实例原子准入。保留原始估算快照及调整流水。
- **验收：** 合成充值、签到、退款、混合币种及缺失价格数据不能被误标为请求消费或已对账；每笔调整可追溯且不改写旧回执。若新增硬预算，必须定义未知费用策略并验证并发预留、取消释放和重放幂等。

## 8. 中：响应缓存覆盖面较窄，不能预期它降低典型工具/流式会话成本

- **分类/影响：** 有意保守的能力边界。对于使用 Responses、WebSocket、工具或流式输出的工作流，启用缓存通常仍会正常转发，不产生该功能的复用收益。
- **已观察事实：** [request_cache_policy.go:40](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/request_cache_policy.go#L40) 排除流式，`:43` 只接受 chat completions/messages，`:66` 排除工具/状态字段，`:71` 要求显式 temperature=0。[request-cache.md:38](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/request-cache.md#L38) 还排除实际转换、OAuth和自定义改写；`:50` 明确命中保留原 JSON usage，所以自行累计 usage 的客户端必须识别缓存响应头。
- **事实/风险边界：** 当前实现符合文档，不能称为“缓存失效”。重复 usage 的风险属于下游统计解释；[request_cache_http.go:62](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/request_cache_http.go#L62) 确实以零新增上游费用/用量结算缓存命中。
- **改进：** 先利用现有 bypass 原因统计量化目标工作流可缓存比例与节省金额，提供客户端识别说明。仅在收益明确时扩展无状态 Responses 文本等单一场景，为每种场景单独定义安全键、完成语义和计费。
- **验收：** 扩展前报告真实适用比例而非总命中次数；新增场景证明权限撤销、身份隔离、清空代际、取消/半写、无重复计费。工具副作用和会话状态继续绕过，除非另有完整正确性证明。

## 已有优势及不再列为开放问题的修复

- **可靠 Token 结算已经落地。** 独立 FULL/WAL journal、固定事件 ID、主库事务回执及 hybrid 权威统计回写具备明确恢复路径。已阅读 [billing_service_test.go:76](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/billing_service_test.go#L76) 的未知提交、`:104` 的重开恢复、`:161` 的故障准入，以及 [hybrid_token_settlement_test.go:14](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/hybrid_token_settlement_test.go#L14) 的副本修复测试。没有将普通历史日志可靠性与它混为一谈。
- **站点凭证的近期加固完整且与渠道 OAuth 不同。** [site_credentials.go:35](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_credentials.go#L35) 共用持久账号租约；`:67` 保存加密 pending 并 CAS，`:218` 兑换前持久 claim；未知结果不盲目重放。已阅读 [site_credential_durable_test.go:15](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_credential_durable_test.go#L15) 的重建恢复和 [site_credential_review_followup_test.go:114](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_credential_review_followup_test.go#L114) 的新人工会话修复测试。
- **上游模型消失和投影恢复已有正面证据。** [site_control.go:928](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_control.go#L928) 不再以 facts 非空为快照条件，保留 stale 证据用于后续协调；[site.go:1388](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/site.go#L1388) 附近空模型路径和 `:1588` 停用路径保留渠道身份/历史；[config.go:514](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/config.go#L514) 更新显式开关的恢复意图。[site_projection_marker_test.go:120](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/site_projection_marker_test.go#L120) 覆盖最新显式开关、重复停用、空清单再恢复。因此不延用早期“删历史/空集合不清理/开关意图丢失”的结论。
- **路由诊断与实际候选共享实现。** [route_selection.go:81](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/route_selection.go#L81) 明确候选池与后续 Key/协议/RPM 阶段边界；[model_route_runtime_test.go:40](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/model_route_runtime_test.go#L40) 将诊断和合成真实回退历史对照。统一模型权限、冷却、轮询与 token 隔离的粘性有对应实现/测试，不能将早期工作台缺失当作当前缺陷。
- **余额和缓存没有通过伪造数据掩盖不完整。** [site_balance_partial_history_test.go:49](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_balance_partial_history_test.go#L49) 起覆盖局部成功、stale、新成员、币种变化与缺失成员；[request_cache_test.go:61](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/request_cache_test.go#L61) 覆盖代际失效，`:179` 覆盖身份隔离；[request_cache_admission_integration_test.go:79](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/request_cache_admission_integration_test.go#L79) 覆盖 journal 故障下缓存命中也停止准入。本轮不声称这些测试重新执行通过。

## 建议实施顺序与验证边界

第一批优先解决 1、2、3，分别补齐渠道 OAuth 轮换持久性、渠道预算恢复和业务结果落库状态；随后处理 4，隔离通知网络延迟。第二批按部署需求选择 5、6 的历史恢复与容量治理。7、8 应作为明确新增能力立项，避免把保守语义放宽当作修 bug。

本报告证明的是当前源码路径和现有测试的覆盖内容，不证明实际故障已经发生、当前发布包与源码一致，或真实 MySQL/PostgreSQL/供应商行为已验证。后续实现验收应先使用隔离 SQLite、合成上游和故障注入；其他数据库/独立进程故障验证需另行安排。本轮未进行任何实现。
