# O06/O07 持久恢复与更新中心最终整合验证

日期：2026-12-11。工作分支：`feat/personal-experience-20261207`。本轮保留工作区未提交修改，不提交、不推送、不发布、不操作生产数据。

关联：[主计划](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)、[补验计划](../../superpowers/plans/2026-12-11-recovery-contract-followup.md)、[O06](../../superpowers/plans/2026-12-11-o06-hybrid-replication-recovery.md)、[O07](../../superpowers/plans/2026-12-11-o07-update-center.md)、[O08 准备](../../superpowers/plans/2026-12-11-o08-rehearsal-preparation.md)。

## 最终门禁

| 检查 | 最终结果 | 本地原始证据（仓库上级目录） |
| --- | --- | --- |
| `go test -tags sonic ./... -count=1 -json` | 退出 0；38 个包通过；6,211 个测试通过（含子测试）；6 个测试跳过；5 个无测试包；0 失败、0 未结束包/测试、0 无效 JSON 行 | `.tmp-o06-o07-o08-full-final.jsonl` |
| `go vet -tags sonic ./...` | 退出 0 | `.tmp-o06-o07-o08-vet-final.log` |
| 后端 `go build -tags sonic` | 退出 0；本地隔离产物 `.tmp-o06-o07-final.exe` | `.tmp-o06-o07-build-final.log` |
| `npm --prefix console test` | 695/695；0 失败、0 跳过 | `.tmp-o06-o07-console-final.log` |
| `npm --prefix console run typecheck` | 退出 0；应用与测试类型检查通过 | `.tmp-o06-o07-typecheck-final.log` |
| `npm --prefix console run build` | 退出 0；更新嵌入用 `web/console` 资源 | `.tmp-o06-o07-console-build-final.log` |
| 本批 9 份文档相对链接 | 全部可解析 | `.tmp-o06-o07-docs-targeted.log` |

全仓 Go 命令使用工作区上级 `.tmp-go-cache-r07` 与 `.tmp-go-tmp-r07`，日志完整保留。最终复核逐行解析 Go JSON，按包/测试身份核对终态；没有把中途计数、空日志或进程仍运行当作完成。该门禁包含本轮最终 O06/O07 修复及 O08 runner 默认测试；带 `o08rehearsal` 标签的组件观测测试由 O08 专属演练执行，不在默认 sonic 全仓测试中重复计数。

六个跳过项单列，不计入通过数：

- Windows 文件权限语义：`TestJournalSetsPrivatePermissions`、`TestJournalPreservesExistingParentPermissions`。
- 缺少 native sample fixture：`TestIsValidGeminiThoughtSignature_AgyNativeSamples`、`TestInspectGrokEncryptedContent_NativeSamples`、`TestInspectGrokEncryptedContent_RejectsAgyGeminiThoughtSignatures`。
- 未配置真实 MySQL：`TestAllTablesMySQLIntegration`。

## 审查与行为证据

O06 旧实现只有进程内 outbox，旧“重启”测试只换远端连接，原完成标记已撤回并保留此修正记录。现已完成本地历史/outbox 同事务、远端历史/receipt/Key 健康同事务、两条通道连续确认游标、进程退出重开与幂等重放。独立审查五项 Important 均先 RED 后 GREEN：删除后复活、主库清理锁堵本地、通道间阻塞、Key 健康丢失、已知凭据回显。启动同步删除代际及四项并发/恢复测试重复 5 次也通过。

O06 失败与修复证据保留在仓库上级 `.tmp-o06-*-red*.log`、`.tmp-o06-isolation-red.log`、`.tmp-o06-generation-red.log`、`.tmp-o06-sql-review-red.log`、`.tmp-o06-sql-generation-red.log`、`.tmp-o06-sql-edges-red.log`；最终目标/审查/重复验证分别见 `.tmp-o06-final-target.log`、`.tmp-o06-sql-review-green-final.log`、`.tmp-o06-concurrency-repeat.log`。未用源码正则替代恢复行为测试。

O07 七项审查缺口已通过行为测试关闭：稳定渠道重定向、从真实目标/渠道重算分类、SHA-256/平台制品绑定、替换前真实 readiness 证据、public/admin 分类一致、失败保留成功时间并显示错误、真实渲染中文检查清单。另补最近成功检查标签以及零/无效时间不显示。检查更新入口仍只读，缺失现场证据时保持 blocked。

## O08 与剩余边界

O08 只完成隔离演练准备：runner 自测 12 个顶层测试（含 21 个负向协议场景），最终独立完整轮 223.548 秒、9/9 场景、12/12 命令、27/27 指定顶层测试通过，既有 JSON 验证器独立复核 27/27。第一次冷编译超时和 `source_changed_during_run=true` 均保留；短测绑定固定源码快照，不能冒充整个工作树的长期验收。详见 O08 子计划与归档。

没有运行真实 MySQL/PostgreSQL/WebDAV、真实磁盘故障、正式二进制升级/回退、公开发布、72 小时同服务持续观察或经授权部署 7 日观察。O08 主验收保持未完成。

全量文档链接检查仍受既有研究采集副本的相对链接及旧截图缺失影响，见 `.tmp-o06-o07-docs-final.log`；本批文档单独检查通过。`git diff --check` 的既有 `internal/storage/migrate.go:1005` 尾部空行未改，排除该文件后的检查通过。这两项不写成全仓检查全绿。

本轮 O06/O07 本地交付门禁齐全，恢复主计划两项完成，累计 30/40。G02 最终发布资源一致性、O08 长期证据及 L01–L08 继续按主计划推进。
