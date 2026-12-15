# 2026-12-14 升级审查修复与最终验证

## 结论

本轮独立审查提出的 20 项 F01–F20 问题已经完成产品修复，并在当前工作树上完成统一验证。修复范围还包括 O03/O04 原先只有契约、未接入真实执行路径的交付缺口，以及独立复核发现的三库锁域、硬链接绕锁、共享在线 journal、回执双向覆盖和恢复集搬迁问题。

这份记录只证明隔离 SQLite、合成上游、本机前端构建和当前 Go 工作树的本地结果；不把真实 MySQL/PostgreSQL、真实提供商、Docker 网络、race、生产升级或长期观察写成已通过。

## 统一验证

| 门禁 | 命令/证据 | 结果 |
| --- | --- | --- |
| Go 全仓 | `go test -p 2 -tags sonic ./... -count=1 -timeout=25m -json` | 退出码 0；6,987 个测试节点通过、7 个跳过、0 失败；43 个有测试包通过，4 个无测试包跳过 |
| Go 静态检查 | `go vet -p 2 -tags sonic ./...` | 退出码 0 |
| Go 构建 | `go build -p 2 -tags sonic -o .superpowers/fixes-20261214/pivotflow-verified.exe .` | 退出码 0 |
| 控制台单测 | `console/npm test` | 756/756 通过 |
| 控制台类型检查 | `console/npm run typecheck` | 退出码 0 |
| 编译后 CLI | `go test -p 2 -tags sonic . -run 'TestMaintenanceOfflineExecutionMigratesAndCapturesRecoverySet\|TestMaintenanceOfflineCLIExistingAndMissingDatabase\|TestUnknownStartupArgumentsNeverOpenDatabase\|TestStartupRejectsOwnedDatabaseBeforeOpeningAnyStore'` | 4 个顶层场景及全部子测试通过；包含真实编译程序的迁移、双 journal 分批恢复、捕获、恢复验证、只读检查和三库锁拒绝 |
| 前端浏览器 | `.superpowers/fixes-20261214/console/browser-current/results.json`、`catalog-browser-current/result.json` | 本轮重新执行分别为 10/10 与 16/16；使用隔离静态服务和合成 API |

原始机器可运行的全量日志保存在 `.superpowers/fixes-20261214/go-all-final.jsonl`，运行摘要在 `.superpowers/fixes-20261214/go-all-final-run.json`、`.superpowers/fixes-20261214/go-vet-final-run.json`、`.superpowers/fixes-20261214/go-build-final-run.json` 和 `.superpowers/fixes-20261214/console/current-run.json`。

O06 专项复核另见 `.superpowers/fixes-20261214/storage/o06-current-final.txt`：重启测试关闭原 primary 后按**同一文件路径**重新打开，并用重启前已存在的 sentinel request trace 断言原数据仍在；随后再验证 outbox 重放和第二次重放幂等。此前一个仅用于测试的夹具会新建替代库，已在最终全仓门禁前修正，不能把旧夹具结果当作重启证据。

## F01–F20 对照

| 编号 | 修复与验证 |
| --- | --- |
| F01 | 容器模式默认监听 `0.0.0.0:PORT`，普通程序仍默认回环；显式 `BIND_ADDRESS` 优先。入口测试和发布配置检查覆盖，真实 Docker daemon/网络未在本机执行。 |
| F02 | CSV/重建在事务内恢复删除代际与持久 tombstone；新日志进入本地历史和 outbox。存储定向回归与全仓 Go 通过。 |
| F03 | Hybrid 镜像同步权威 generation、删除状态和精确 revision；镜像未修复时阻止错误确认。存储 84 节点定向回归与全仓 Go 通过。 |
| F04 | 账号/站点硬删除记录 `(account_id, site_id)` 见证；已证明删除目标的结果可幂等终结且不复活业务数据，未知目标仍保留失败。站点定向测试与全仓 Go 通过。 |
| F05 | 显式 ID 重建和删除保留 revision floor，旧编辑器不会因重建重新有效。配置持久化回归通过；修复前已物理删除且没有历史 floor 的数据不能补造旧 revision。 |
| F06 | 配置镜像写入主库权威 revision，修复副本漂移；同代际保留正确 Key 健康，跨代际不继承。存储定向回归与全仓 Go 通过。 |
| F07 | 非空启动参数严格进入维护解析，未知/残缺参数在打开存储前失败。真实子进程测试通过。 |
| F08 | 权重轮询按 canonical 模型组隔离状态，别名共享同一序列。路由定向回归与全仓 Go 通过。 |
| F09 | 健康采样独立于是否启用全局排序，可靠性/延迟策略不再因排序关闭而没有样本。健康和路由回归通过。 |
| F10 | 成本判定使用最终重定向及请求规则对应模型；有歧义时保守为未知，不把原模型价格套到最终模型。代理回归通过。 |
| F11 | 自动 Responses 转换保留可表达的生成限制；不能表达时保留兼容 Chat 路径或明确拒绝。固定上游适配说明与协议回归通过。 |
| F12 | 带句点模型名的模型级拒绝不会污染 URL 级协议能力缓存。协议能力回归通过。 |
| F13 | 空模态数组保持非 nil 数组，兼容旧 null 历史；已知模型的 null 仍拒绝。人工覆盖记录、历史、事实克隆与覆盖投影均保持数组；Go、控制台单测、类型检查和浏览器回归通过。后续投影与克隆补验见 [F13 验证](../2026-12-15/F13-modality-projection-verification.md)。 |
| F14 | 策略编辑器跨分页保持挂载和草稿，访问过的页一并保存。控制台 756 项与浏览器回归通过。 |
| F15 | 导出任务保存开始时的筛选和 token 范围，完成提示明确描述捕获范围，不冒充当前界面范围。控制台和浏览器回归通过。 |
| F16 | O03 屏障现在要求真实停写/排空，并由离线捕获锁住主库、billing、outcome 三个文件；活动实例或 pending 会拒绝捕获。O03、维护和三库锁测试通过。 |
| F17 | O03 对 receipt ID 做完整载荷双向核对；重复 ID 的不同载荷、主库缺失、导出缺失和 orphan 均拒绝，不再重建累计结算。独立 RED 证据与修复后 O03 回归均保留。 |
| F18 | 请求尝试记录真实 HTTP 状态码，SSE 语义限流不再计入物理 HTTP 429；语义状态仍单独保留。代理回归通过。 |
| F19 | 缓存收益只在 hit、reused、success 同时成立时计入；取消和失败不算成功命中。缓存回归通过。 |
| F20 | URL Exact 冲突与 OAuth 冲突分类分开；空的非 OAuth diff 不再误归 OAuth。管理渠道冲突回归通过。 |

## O03/O04 实际交付

- O03 现在提供真实 `CaptureOfflineRecoverySet` / `VerifyRecoverySetFile` 路径：版本 2 清单、六项制品摘要、独立 key proof、相对路径、目录内约束、临时克隆、schema/integrity/credential 检查、receipt 双向一致性和两个 journal 的幂等重放。
- O04 现在提供 `--check`、`--migrate-only`、`--restore-verify` 实际入口；check 只读且不创建缺失库/密钥，迁移先快照、每个 journal 一批并可续跑，恢复验证调用 O03 实际 API，不启动 HTTP、调度、Webhook、WebDAV 或上游。
- 额外锁域修复要求正常入口、维护入口和 O03 捕获共同锁住 primary、billing、outcome；硬链接、文件/父目录别名、重复源和部分获取失败均有回归。共享在线 journal 的独立 P1 已以“锁前拒绝、pending 不变、主库字节不变”验证。
- 恢复集路径改为相对清单目录，整包移动后仍能验证；key 素材不复制进恢复集。

## O06 Hybrid replication

- 本地 history 与 durable outbox 同事务写入；`logs` 与 `request_traces` 使用独立 lane 和连续确认游标，较晚确认不能跨过更早缺口。
- 进程退出后重新打开同一路径的 local/primary 数据库，缺口、outbox、保留期保护和恢复游标继续有效；重放可限量、可重试、重复执行不重复插入。
- 结算账本保持独立，不被 history replay 混入；远端 receipt、日志和 Key 健康写入保持事务边界，载荷校验失败不确认本地事件。
- O06 既有总账完成数不变；本轮只是把其修复后的专项证据和测试夹具校正纳入最终收口记录。

## 模型测试与模型事实

两者不是同一件事，也都**不是“判断模型真伪”的单一裁判**：

- **连通测试**回答“现在用指定 Key、协议、模型和参数发起一次请求，是否成功、耗时如何、错误是什么”。它是一次时点、带环境和凭证上下文的运行证据，不证明模型名称由官方持有，也不证明所有能力、价格或长期稳定性。
- **模型事实/模型资料**回答“系统当前掌握的模型元数据是什么、来自哪里、何时观察、哪些字段未知、是否有人工覆盖、价格属于哪种语义”。它是带来源和不确定性的资料投影，不是签名验证、身份认证或真伪检测器。
- **模型路由**是另一层：回答“请求在当前策略、授权、健康和能力约束下会选谁”，不应和资料或连通测试混成一个结果。

因此单独保留“模型资料”一栏是有必要的，但它应明确标注来源、观察时间、未知/不支持、人工覆盖和“非真实性认证”边界。当前控制台统一为一个“模型”入口，内含“可用模型 / 连通测试 / 模型资料”三个标签；旧 `/model-catalog` 和 `/model-test` 仍兼容，模型路由保持独立入口。

## 未关闭的边界

- 原 O08 段在第 1,472 个样本后中断。后续各段按[连续性记录](O08-launcher-continuity-verification.md)独立验收。7 日真实部署观察尚未执行。新版[本地预览](LOCAL-PREVIEW-verification.md)使用单独的演示库。
- 真实 MySQL/PostgreSQL、真实上游/凭证/账单、Docker 外部网络、race、生产升级、真实磁盘故障和多实例压力仍未验证。
- 修复前已硬删除且无删除见证的孤立站点结果需要人工身份核对；不能安全自动丢弃。
- 修复前已物理删除的配置无法恢复历史 revision floor；历史质量统计不重写。
- O03/O04 的本地 SQLite 结果不等于生产 RPO/RTO 或真实 WebDAV/切换演练。
