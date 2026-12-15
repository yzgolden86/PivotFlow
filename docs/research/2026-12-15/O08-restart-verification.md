# O08 系统重启与独立长测段核对

2026-12-15，Asia/Shanghai。[总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)的 72 小时测试和 7 日部署观察均待验。以下时间带 `Z` 的为 UTC。各段独立保留，时长不相加。

## 系统重启前的记录

[上一段](../2026-12-14/O08-launcher-continuity-verification.md)的第 381 个样本采于 `2026-12-14T16:30:32.4161528Z`，距服务启动约 6 小时 20 分。北京时间 12 月 15 日 00:31:15，Windows 记录事件 1074。旧服务在 00:31:16 收到关闭信号并完成优雅关闭。系统随后记录事件 6006、Kernel-General 13、Kernel-General 12 和 6005，分别发生在 00:31:19、00:31:25、00:31:41 和 00:31:54。

原始 state.json（本地记录 `../2026-12-14/o08-soak/run-20261214T100923Z-isolated/state.json`） 停在 `running`。只读查询于 `2026-12-14T17:05:32Z` 确认 runner PID `42180` 已消失，返回 `interrupted` 和退出码 1，查询前后原状态文件 SHA-256 相同。本地查询输出保存在 `.superpowers/g02-gemini-sse-20261215/old-status.json` 和 `old-status-stderr.log`。未记录独立末次采样，不能推算剩余运行时间或把最后一次请求计为成功。

| 旧段逐分钟采样（本地记录 `../2026-12-14/o08-soak/run-20261214T100923Z-isolated/samples/samples.jsonl`） | 核对结果 |
| --- | --- |
| 连续性 | 序号 1–381 连续，采样期内 0 次服务重启、0 个错误样本 |
| 负载 | 1,521 次尝试，1,488 次成功、32 次取消、0 次已记录失败，末次采样还有 1 次未归类 |
| 合成上游 | 1,520 次推理，528 次流式，32 次取消 |
| 健康和队列 | 375 个 `healthy` 和 6 个 `working`。后者各有 1 条日志在缓冲，下一次采样均为 `healthy` |
| 结算 | `pending` 与 `unpersisted` 采样峰值均为 0，最后 `settled=1488`。合成模型缺少定价，未验证真实金额 |
| 资源 | 工作集 37,085,184–45,293,568 B，goroutine 28–33，SQLite 主文件从 647,168 B 增至 3,497,984 B，不含 WAL 和 SHM |

## 重启后的独立段

新段状态（本地记录 `o08-soak/run-20261214T170529Z-gemini-sse/state.json`）的运行 ID 为 `89966f5b70ce6af3`。服务于 `2026-12-14T17:05:34.3189741Z` 启动，连续 72 小时目标为 `2026-12-17T17:05:34.3189741Z`，即北京时间 **2026-12-18 01:05:34**。每 15 秒施加一次合成负载，每分钟采样。版本检查、渠道巡检、模型目录联网同步间隔均为 `0`。

| 身份 | 值 |
| --- | --- |
| runner | PID `31124`，SHA-256 `50647579950dc44d7277a2ac1c41dfb3301c175dfabfd891b51a54eb9e6f85d6` |
| 服务 | PID `2600`，SHA-256 `d069dd108d3f702ae4d5a5284380e5e53deb03b1177fa6f67042a7d71d9ab4ca`，与[本地预览](../2026-12-14/LOCAL-PREVIEW-verification.md)使用同一构建、不同进程和数据库 |
| 作业 | `.tmp-o08-launchers/run-20261214T170530Z-d139bf02/launcher.json` 记录 `runner_in_job=true`、`detached_from_launcher_job=null`，无法确认与宿主作业的关系 |

第 9 个样本（本地记录 `o08-soak/run-20261214T170529Z-gemini-sse/samples/samples.jsonl`）采于 `2026-12-14T17:13:35.3789486Z`。只读查询记录 `running`、同一服务进程、33 次尝试均成功、11 次流式、0 次失败、0 个错误样本和 0 次重启。此时 `acceptance_eligible=false`，`final_sample_recorded=false`。此快照仅用于确认新段成功启动。

在仓库根目录读取实际进度。

```powershell
pwsh -NoProfile -File scripts/o08-soak.ps1 -Status -Output docs/research/2026-12-15/o08-soak/run-20261214T170529Z-gemini-sse
```

到达目标时需检查最终报告、独立末次采样、进程连续性、队列与结算。出现中断后保留证据并从新进程重新计时。7 日真实部署观察需要另行授权，尚未执行。
