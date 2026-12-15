# 请求日志自动刷新回归修复

**Goal:** 完整请求页沿用既有 `auto_refresh_interval_seconds`，停留页面自动更新请求列表和汇总。

**Implementation:** `LogsPage`独立读取设置并传给`RequestHistoryView`；列表与汇总各自阻止重叠刷新。只在页面可见且未打开详情时轮询，回到前台即时补读。间隔0关闭轮询，正值取整为秒。保留手动刷新、范围/分页/草稿、同范围快照、12秒读取超时与旧响应隔离。

**RED:** `.superpowers/sdd/2026-12-09-log-auto-refresh-plan/browser-red/result.json`：设置初始为0，合成API增加日志后3.5秒依然只显示旧行；只有首次列表/汇总读取，没有设置读取和轮询。纯浏览器合成GET，无外部网络或写入，HTTP服务正常关闭。

**Verification:**

| Gate | Result |
| --- | --- |
| 自动刷新浏览器 | 28/28：1秒/2秒/0关闭、手动刷新、设置故障/慢设置、列表与汇总慢读/503/真实12秒deadline、首次列表/汇总失败和挂起、前后台、详情暂停、分页/筛选/草稿、迟到成功/错误、手动与轮询竞争、卸载/重挂/重载、原历史/进行中轮询、1440/1280/1024/390及暗色；无意外API事件，HTTP服务已关闭。记录：`.superpowers/sdd/2026-12-09-log-auto-refresh-plan/browser-final/result.json`。 |
| R02局部读取浏览器 | 56/56通过，服务已关闭：`.superpowers/sdd/2026-12-09-log-auto-refresh-plan/r02-regression/result.json`。 |
| 原请求历史页回归 | 49项检查通过，`passed=true`、无unexpected browser events。记录：`.superpowers/sdd/2026-12-09-log-auto-refresh-plan/request-history-final-03/qa-result.json`。 |
| 原请求历史综合布局 | 22/22通过，服务已关闭：`.superpowers/sdd/2026-12-09-log-auto-refresh-plan/history-current-regression/result.json`。 |
| console | `npm test` 633/633、`npm run typecheck`、`npm run build`退出0；记录同目录 `console-test-final.log`、`typecheck-final.log`、`build-green-01.log`。 |
| Go构建 | `go build -buildvcs=false -tags sonic -o .superpowers/sdd/2026-12-09-log-auto-refresh-plan/pivotflow-log-preview.exe .`退出0。普通构建无法获取VCS stamp（当前worktree的git命令差异），禁用VCS stamping后构建通过。 |
| 代码审查 | 独立只读审查未发现Critical/Important。首次列表/汇总失败与汇总超时由补充浏览器矩阵直接覆盖。 |

浏览器主视觉：`.superpowers/sdd/2026-12-09-log-auto-refresh-plan/browser-final/automatic.jpg`；移动：`automatic-mobile.jpg`。源码SHA-256：`LogsPage.tsx` 见`browser-final/result.json`，`RequestHistoryView.tsx`见同字段。

Ruling：本修复不热同步其他浏览器窗口所改的刷新间隔；重新进入页面/重载会重新读取设置。独立审查范围限定于日志修复；与本修复无关的R07代码不作完成判断。无真实部署、生产、实际上游或长期运行结论。

## Final Binary Verification · 2026-12-10

最终前端构建、协议修复和Go静态检查完成后重新构建二进制：

| Gate | Result |
| --- | --- |
| 最终二进制 | `.tmp-log-auto-refresh-e2e/pivotflow.exe`；SHA-256 `615ef680657db4131ad9f8c2dbdcdb3f7a31bc877a42d098a4b2482e50356cc9`。协议smoke使用同一SHA的独立构建，哈希一致。 |
| 真实旧库迁移 | 复制 `data`；启动前`auto_refresh_interval_seconds`为`0/0`，最终二进制启动后为`5/5`。原库未被修改。 |
| 正常自动刷新 | 运行中向复制库插入请求，页面约`4.932s`自动显示，无需手动刷新；同时产生列表与汇总各一次新读取，刷新按钮标题为“已启用自动刷新：每 5 秒”。 |
| 显式关闭与手动刷新 | 设为0并重载后6.5秒内自动读取为0；插入的新请求未自动出现；点击刷新后可见。 |
| 上游日志 | 恢复5秒后，上游日志页读取同一间隔并显示相同标题。 |
| 浏览器健康 | `pass=true`；0 page/console error，0 HTTP ≥400，无意外网络，服务已关闭。证据：`.superpowers/sdd/2026-12-09-log-auto-refresh-plan/real-db-e2e/run-1796851091553/evidence.json`。 |
| 截图 | 自动刷新：`.superpowers/sdd/2026-12-09-log-auto-refresh-plan/real-db-e2e/run-1796851091553/automatic.png`；显式0后手动刷新：`manual-after-disabled.png`；上游日志：`history-enabled.png`。 |
| 最终全量门禁 | Go全量、633/633 console、typecheck、frontend build、go vet、`git diff --check`全部通过。Go vet首轮发现R07测试适配器按值复制原子计数器，改为指针接收者后该包及R07定向测试通过。 |

执行环境说明：系统Python 3.14.2在本机复现了与PivotFlow无关的`asyncio.create_subprocess_exec(stdin=PIPE)` `WinError 5`；真实浏览器验收改用仓库可用的Python 3.12隔离环境和Playwright 1.60.0完成。该环境问题未通过修改产品代码掩盖。
