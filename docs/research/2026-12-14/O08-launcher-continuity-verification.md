# 2026-12-14 O08 后台运行连续性补验

> 2026-12-15 更新。下文的 `run-20261214T100923Z-isolated` 在第 381 个样本后因 Windows 重启中断。以下为运行中的历史快照，当前段、旧段趋势与查询命令见[重启核对](../2026-12-15/O08-restart-verification.md)。

后台启动、只读状态识别、故障收尾和本地回归均已验证。[主账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)仍为 37/40。独立的 72 小时合成观察尚未完成，另需经授权的 7 日真实部署观察。本文时间均为 UTC。

## 本次运行

新段状态（本地记录 `o08-soak/run-20261214T100923Z-isolated/state.json`）记录服务于 `2026-12-14T10:10:31.7696173Z` 启动，目标为 `2026-12-17T10:10:31.7696173Z`。目录名取自构建前的发起时刻。每 15 秒向本机合成上游发起负载，每分钟采样。独立读取状态时，服务和 runner 的 Windows 创建时间均与记录一致。

| 观测项 | 实测值 |
| --- | --- |
| runner | PID `42180`，SHA-256 `50647579950dc44d7277a2ac1c41dfb3301c175dfabfd891b51a54eb9e6f85d6` |
| 固定服务 | PID `26492`，SHA-256 `ad4be055645f823045638304eac1112c00a1914b3f5cdb2a1f598f6a77996dff` |
| 隔离 | 独立工作目录、SQLite 和两个 journal。启动前写入版本检查、渠道巡检、模型目录同步间隔 `0`，启动后经管理接口核对三项均为 `0` |
| 截至最后样本 `2026-12-14T13:56:32.6631404Z` 的只读状态 | 227 个样本，905 次尝试；886 次成功、19 次主动取消、0 次失败，0 个错误样本、0 次重启，0 次连续性断点。`acceptance_eligible=false`、`final_sample_recorded=false` |
| 同一状态中的上游与流式计数 | 905 次上游推理、19 次上游取消、314 次流式请求；服务进程保持同一 PID，连续墙钟约 13,560.89 秒 |
| 作业状态 | `.tmp-o08-launchers/run-20261214T100924Z-e6f8bf2b/launcher.json` 记录 `runner_in_job=true`、`detached_from_launcher_job=null`。当前宿主的作业归属无法进一步确认 |

本次观察沿用固定服务，以保证同进程连续记录。[新版控制台预览](LOCAL-PREVIEW-verification.md)单独运行，两个二进制的摘要和数据库均不同。

在仓库根目录执行以下只读检查。`running` 需要结合心跳、PID 和创建时间判断。若状态为 `interrupted`，返回非零且不改写原记录。检查结束时优先读取 `report.json`。

```powershell
pwsh -NoProfile -File scripts/o08-soak.ps1 -Status -Output docs/research/2026-12-14/o08-soak/run-20261214T100923Z-isolated
```

## 已中断记录

各段独立保存，未合并时长。下表的末样本均在 2026-12-14。除主动停止的一段外，缺少可判定退出根因的证据。

| 目录 | 末样本 | 样本数 | 成功 / 取消 | 观察结果 |
| --- | --- | ---: | ---: | --- |
| `2026-12-13/o08-soak/run-20261213T014633Z` | 02:17:43Z | 1,472 | 5,760 / 125 | 只读查询返回 `interrupted` 和退出码 1，前后文件摘要一致 |
| `run-20261214T035807Z` | 04:29:21Z | 32 | 123 / 2 | runner 和服务均已退出 |
| `run-20261214T052707Z-detached` | 06:02:11Z | 36 | 138 / 3 | 06:36Z 查询报告中断，日志无正常收尾 |
| `run-20261214T063825Z` | 06:46:29Z | 9 | 33 / 0 | 两进程在 06:46:30Z 退出，退出码均为 1 |
| `run-20261214T074808Z-foreground` | 08:17:12Z | 30 | 115 / 2 | 前台段亦中断，查询未改写原状态 |
| `run-20261214T090418Z-v2` | 09:12:16Z | 9 | 32 / 0 | 日志出现外部版本检查结果，核对进程身份后主动停止，服务优雅关闭。该段排除在隔离长测之外 |

## 修复与复核

- Windows 后台使用独立隐藏控制台。受控测试中，关闭发起者作业后仍有心跳。服务在挂起时绑定专用 Job Object，强制结束 runner 会回收服务。正常停止仍优雅排空。系统重启、注销或宿主回收后须另开连续段。
- v2 使用实测创建时间。旧 v1 仅对估算的服务时间保留两秒兼容。采样按服务创建时刻划分周期，要求计划与实测落在相应周期。缺周期、时间倒退、丢序号、丢进程、缺队列或文件观测都会保留失败原因。独立末次采样不能补缺口。
- 定时和最终样本使用同一写入、同步及计数路径。此前短测末次已成功 31 次，旧报告只记 29 次，该统计已作废。报告写入失败会保留失败终态。负载需有成功与上游推理，失败后须观察到后续成功，收尾时所有尝试均须归入成功、失败或取消。
- 修复后短测 `review-fixed-094128/report.json` 的实际墙钟为 60.8524742 秒。13 个样本含独立末次，60 次业务尝试中 59 次成功、1 次主动取消、0 次失败。21 次流式、60 次上游推理，上游观察到 1 次取消。末样本与报告一致，服务优雅关闭。此段 runner 摘要为 `1e3490e7…`，随后同步了 `-list` 说明和请求序号字段名。

## 本地验证

原始证据位于 `.superpowers/sdd/2026-12-14-o08-launcher-continuity-followup/`。首轮 7,003 和中间轮 7,029 个通过节点均早于最终修复。

| 检查 | 结果与证据 |
| --- | --- |
| `go test -p 2 -tags sonic -mod=readonly ./scripts/o08soak -count=1 -timeout 90s -v` | 29 个顶层测试通过。`runner-final.log` 中 4,320 周期的模拟回归覆盖缺中间、缺末分钟、503 恢复与末请求失败。模拟时长仅用于验证判定逻辑 |
| 故障复核 | `review-red.log`、`review-green.log`、`owner-red.log`、`owner-cancel-green.log`、`isolation-red.log`、`isolation-green.log` 及 `report-failure-*` 保留修复前后证据 |
| `go test -p 2 -tags sonic,o08rehearsal ./internal/app ./internal/storage -run '^TestO08' -count=1` | `rehearsal-final.log` 中 3 项通过，覆盖通知队列、进程指标、SQLite 磁盘和结算重放 |
| `go test -p 2 -tags sonic ./... -count=1 -timeout=25m -json` | `.superpowers/final-preview-20261214/go-stable-summary.json` 记录退出码 0，7,078 个测试节点通过、7 个跳过、0 失败，43 个包通过，4 个无测试包跳过 |
| 静态检查与构建 | `go vet -p 2 -tags sonic ./...`、Windows amd64 主程序构建、Linux amd64 的 runner、rehearsal、app、storage 四包测试交叉编译均通过 |

达到目标时间后仍需按[演练手册](../../superpowers/plans/2026-12-11-o08-rehearsal-preparation.md)核对完整样本、内存和磁盘趋势、队列排空、请求恢复、采样与签到、续期和结算幂等。当前合成流量未覆盖真实提供商、真实账单、现场恢复或升级。
