# R02 · 独立读取、局部恢复与真实未知状态

状态：交付与本地验收完成。独立只读审查的Important发现已复现并关闭，最终回归证据已核验；计入个人体验主线第4项。真实DB/现场/长期观察仍单独待验证。

## 交付范围

R02 将数据面板、上游日志/进行中和签到中心拆成独立的有界读取区域。一个依赖失败、变慢或超时，不再把已经确认的其他区域清成空数据；同范围已有快照会保留并标注读取状态，首次失败、未知数据和确定空结果分别显示。局部重试只重新读取对应依赖，强制重试会替换挂起的缓存请求，迟到结果不能覆盖更新后的缓存或页面。余额记录在首次读取失败后可以由轮询/手动读取恢复，主统计读取期间不重复发起轮询。签到页卸载后，迟到的任务完成通知不再重新读取已卸载页面；StrictMode 重挂载仍可恢复正常读取。

涉及的主要文件：

- `console/src/pages/StatsPage.tsx`
- `console/src/pages/LogsPage.tsx`
- `console/src/pages/CheckinsPage.tsx`
- `console/src/api.ts`
- `console/src/pages/balanceHistoryPolling.ts`及测试
- `console/src/pages/balanceHistorySnapshot.ts`及测试
- `console/src/siteReadCache.test.ts`
- `console/src/pages/checkinReadLifecycle.ts`及测试
- `console/src/components/ReadFeedback.tsx`和样式
- `scripts/local_read_isolation_smoke.py`

## 失败先行证据

R02 的失败先行记录保留在 `.superpowers/sdd/2026-12-08-local-read-isolation-plan/`：

| 缺陷 | RED证据 | 关闭依据 |
| --- | --- | --- |
| Stats 的统计、选项、汇总原先由整体 Promise gate 绑定 | `browser-stats-main-red`、`browser-dependencies-red` | 各区域成功内容立即可见，局部错误有独立重试 |
| Logs 的日志列表、筛选 bootstrap、自动刷新设置相互拖累 | `browser-dependencies-red` | 读取区域独立，设置失败不再伪称自动刷新已关闭 |
| Checkins 的 inventory/attempts 共享整体失败状态 | `browser-dependencies-red` | 账号与历史可分别成功、失败和重试 |
| force 重试会复用挂起 inventory/history 请求 | `unit-red.log` | `siteReadCache.test.ts` 的 force replacement 测试通过 |
| 旧请求迟到回写新缓存或清理新请求 | `unit-red.log`中的旧响应缓存断言 | generation/request identity 保护通过 |
| 主统计失败后余额历史不恢复，`unavailable → partial_history` 会丢失已确认记录 | `partial-recovery-red.log` | `partial-recovery-green.log`，并经独立审查复现后修复 |
| 主读进行中余额轮询重叠 | `unit-red.log`、`browser-balance-red` | 忙时显式等待，轮询不重叠 |
| 签到任务在页面卸载后触发新的页面读取 | 源码确认原完成回调无卸载保护；`lifecycle-red.log`仅是新增模块不存在，不能作为行为断言失败证据 | `lifecycle-green.log`及浏览器卸载后完成场景通过；该附属修复没有保留修改前的浏览器RED，不补造记录 |

## 最终验证

目标单测、全量console、类型检查和构建均基于审查修复后的产品源码；浏览器矩阵及回归使用该次最新构建。静态登录测试此前运行，相关源码未改变。完整日志保存在本计划的 SDD 目录。

| 关口 | 实际结果 | 证据 |
| --- | --- | --- |
| R02 独立读取浏览器矩阵 | **56/56通过**，0失败、0意外事件、服务关闭 | `browser-review-final-3-20261208/result.json` |
| R02 指定行为单测 | **15/15通过** | `review-targeted-final-3.log` |
| Console 全量单测 | **587/587通过**，0失败/取消/跳过 | `review-console-final-3.log` |
| Console 类型检查 | 退出0，app/test配置均通过 | `review-typecheck-final-3.log` |
| Console 生产构建 | 退出0，Vite构建完成 | `review-build-final-4.log` |
| R01 浏览器回归 | **21/21通过**，0意外事件、服务关闭 | `r01-review-regression-final/result.json` |
| 余额/采样浏览器回归 | **20个场景通过**，服务关闭 | `balance-review-regression-final/result.json` |
| 请求历史回归 | **4/4通过**，0意外事件、服务关闭 | `history-review-regression-isolated/result.json` |
| 静态登录测试 | **19/19通过** | `web-auth-r02-final.log` |
| Go本地构建 | `go build -tags sonic -buildvcs=false`退出0 | `pivotflow-r02-reviewed.exe`及命令记录 |

R02 浏览器矩阵覆盖正常依赖、503、慢读、超时、局部重试、长错误展开、同范围失败保留、跨范围切换、迟到成功/错误、手动读取与轮询竞争、首次余额失败后恢复、空结果、缓存 force 替换、卸载/返回、键盘触发、390/1024/1280/1440视口及暗色场景。测试使用新浏览器 context，并拦截外部网络、WebSocket和非授权写操作。报告记录：合成网络延迟为0ms；超时场景将12秒前端计时器映射为800ms；没有真实数据库、真实上游或生产凭证。

报告中的 `source_commit` 为 `1eb47f5ca3fbdfb9ffad13e891481be43c417155`；构建产物和 R02 产品源码在验收时仍属于本地工作树，报告同时记录了52个构建资源摘要和8个产品源文件 SHA-256，以便复核构建身份。[可复核JSON摘要](R02-browser-summary.json)同时保留报告散列与当前资源身份：`479b9564eb0db56dae82179f5e863cf7283ee43c9dff6b50990a3075b75bd371`。

提交前仅删除`api.ts`末尾一个多余空行，产品token和行为不变；JSON摘要保留浏览器验收时与最终文件的两个散列，重新执行生产构建退出0，52个资源及总散列保持一致；最后重跑目标集连同生命周期测试为16/16通过（`task-1-tests.log`）。

## 审查与边界

独立只读审查（Nash，`01a25418-274b-7fb1-b022-b9f89242d262`）未发现Critical。Important发现是页面放弃等待后inventory/签到历史的底层fetch仍在运行；实际fetch信号断言先运行5项/6项失败，再加入缓存独立AbortController、最后观察者取消、force/失效取消和兼容回退信号传递，目标集15/15和全量587/587通过。保留其他观察者仍需要的共享请求，避免单个页面取消影响其他读取。真实传输被force/失效替换时中止，更新后的缓存不接受旧结果。

Minor延期记录：重复使用相同默认`CI_RESULTS`运行`make browser-smoke`会因输出目录存在而拒绝。当前保留旧证据，复跑请使用新的输出根，例如`make browser-smoke CI_RESULTS=.tmp-ci/r02-replay-20261208b`；本项不调整所有既有门禁的输出策略。审查者单列未判断的真实DB/上游/CI/部署/长期运行继续由对应任务承担，风险是最终交付仍须完成真实验收。

两轮完整复验暴露应用外壳600ms预载与局部重试计数重叠；确认源码的预载时点后，测试先等待该预载完成再固定计数，保留“仅多一次当前区域请求、其他依赖不变”的断言。最终56/56通过。取消浏览器context时本地静态服务偶有404响应连接已断开的日志，报告0意外浏览器事件；此记录不掩盖测试错误。请求历史并行回归曾在DOMContentLoaded前导航超时，未执行产品断言；原失败记录保留在`history-review-regression-final/result.json`；其他浏览器结束后，独立完整复跑`history-review-regression-isolated/result.json`为4/4通过、0意外事件、服务关闭。原导航超时不被隐藏，也不据此声称已经证明宿主负载是唯一原因。

本项无新增后端持久化，因此磁盘写失败、数据库重启和跨实例恢复不属于本项的新增证明；HTTP读取失败、前端卸载/重载、迟到响应及写前对象可操作性已覆盖。真实数据库、race detector、托管CI、真实上游、现场部署观察和72小时/7日运行仍按 G01/R09/O08 独立验收，不能由本项的合成浏览器或短测替代。没有推送、发版或生产变更。
