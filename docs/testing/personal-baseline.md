# 个人使用验收基线

本基线为个人体验主线 G03 提供确定性输入。它在本机静态服务中加载真实 `web/console` 构建，由合成 GET API 返回数据；不会连接网关、数据库或真实上游。真实数据库、200ms 网络、故障恢复、现场观察与长期运行分别验收。

## 固定输入

生成器版本为2，固定时点为2026-12-07 12:00（UTC+08:00）。所有 URL 使用 `example.invalid`，不包含可用凭证。每次生成独立对象；资源DTO直接来自生成器；仅设置、会话与运行信息复用既有无秘密的测试模板，不能补入额外业务记录。

| profile | 站点 | 账号 | 渠道 | 模型 | 请求摘要 |
| --- | ---: | ---: | ---: | ---: | ---: |
| empty | 0 | 0 | 0 | 0 | 0 |
| single | 1 | 1 | 1 | 10 | 40 |
| personal | 20 | 100 | 100 | 1000 | 100000 |
| pagination | 120 | 120 | 120 | 120 | 4800 |

个人规模每站点5个账号，100个渠道中80个启用。模型按渠道固定分布；停用渠道的模型不算启用渠道提供的可调用项。请求每5条有1条失败，包含401/429/503，其余成功；个人规模为80000成功、20000失败。请求集由索引完整生成，单页时间和内存随页大小增长，不为读20条预先创建10万条对象。完整遍历的单测确认10万请求没有重复或缺口。

`fixture_identity` 由生成器版本、固定时点、profile与规模生成；浏览器报告另外记录生成器/测试工具实际源码 SHA-256，区分未提交的工具变更。身份相同且工具摘要相同才可作为相同输入比较。

## 重放

在项目根目录执行，先按 [开发验证](../development-validation.md) 准备 console 构建和浏览器依赖。

```powershell
make baseline-test
python -B scripts/personal_baseline_data.py --profile personal --offset 99990 --limit 20
python -B scripts/personal_baseline_smoke.py --list-cases
python -B scripts/personal_baseline_smoke.py --root . --output .tmp-ci/baseline-new-run --repeats 3 --max-seconds 600 --interactions
```

输出目录必须不存在，避免覆盖旧证据。`--profile`可选一个或多个不同profile，重复profile、非法重复次数和时限明确拒绝。`--help`和`--list-cases`无需 Playwright，不启动浏览器或服务。

默认4种规模×5页（站点、账号、渠道、模型路由、完整请求）×2宽度（1440、390）×3次，为120个场景。每次使用新浏览器context，日期固定而性能时钟/定时器继续运行。核对初始页精确行数及身份、列表或空态已出现、无页面横向溢出、无意外请求/浏览器异常，保存可视区域截图。`--interactions`另外在5个桌面样本检查120站点50/50/20完整分页、过滤后的列表与汇总、无匹配搜索、请求详情及空/个人规模路由诊断；保留交互前截图。`--case`可选择`--list-cases`列出的具体场景，未知名称拒绝。取消/迟到响应等归相应R任务的具体回归，不能只靠本基线通过证明。

`result.json`包含系统、CPU/内存、Python/Node/Go/Chromium版本、checkout提交、构建文件数和资源SHA-256、工具源码摘要、fixture身份、数据量、时间/时区、DOM节点数、资源数/transferSize及各样本时间。每个预期场景必须恰好出现一次并具备指标，任一错误、意外事件或服务未关闭都会失败。

计时是导航后直到观察到列表或空态的 `performance.now()`，包含浏览器与测试器调度。无网络延迟模拟、无真实数据库，传输量是浏览器 Resource Timing 的 `transferSize`。每组仅3次，`sample_p95_ms`按最近秩取值，等于本组最大观测，不能当作生产p95或SLO证明。

日常 `make verify-fast` 包含纯数据/报告工具测试；手动/每周 Extended verification 和 `make verify-extended` 包含完整浏览器基线。GitHub托管是否实际执行，另按运行记录核验。

## 故障场景索引

下列入口都是隔离合成数据。已有测试提供回归基线，不说明本次评估新发现的R05–R08问题已修复。

| 场景 | 可执行测试/入口 | G03状态与后续归属 |
| --- | --- | --- |
| 401重试 | `TestProxy_KeyRetry_On401` | 本项运行通过；凭证可靠保存另见R06 |
| 429冷却 | `TestProxy_ModelCooldownSSEErrorReturns429` | 本项运行通过；L02/L05继续校验错误语义 |
| 慢首字节 | `TestFirstByteTimeout_StreamingResponseBodyDelayed` | 本项运行通过 |
| 流已提交后超时 | `TestProxy_StreamTimeoutDoesNotRetryAfterResponseCommit` | 本项运行通过 |
| 客户端取消 | `TestReliabilityClientCancellationDoesNotRetryOrCool` | 本项运行通过 |
| 一次性凭证已知结果重启恢复 | `TestCredentialLifecycleRestartRecoversDurablePendingPair` | 本项运行通过；是站点既有机制，不能代替R06渠道测试 |
| 兑换未知后重启不重放 | `TestCredentialLifecycleUnknownExchangeNeverReplaysAfterRestart` | 本项运行通过；R06新渠道故障另外设计 |
| 恢复目标写入失败回滚 | `TestSyncManagerRestoreTable_DestinationWriteFailureRollsBack` | 本项运行通过；不能代替R07业务写失败与R08结算测试 |
| 页面辅助统计慢读/503 | `local_read_isolation_smoke.py`及[R02验收](../research/2026-12-08/R02-verification.md) | R02扩大到各依赖，56项浏览器通过；原history慢读/错误/attempt/model四项回归独立通过 |
| 跨范围旧行/快速切换/迟到读取 | `channel_read_scope_smoke.py`及[R01验收](../research/2026-12-08/R01-verification.md) | R01失败先行及21项200ms合成浏览器通过，含写交错/HTTP写失败/卸载恢复 |
| 72小时/7日运行、现场余额观察 | R09/O08独立证据 | 尚未进行，不以短测代替 |

八项Go基线可一次重放：

```powershell
go test -tags sonic ./internal/app ./internal/storage -run '^(TestProxy_KeyRetry_On401|TestProxy_ModelCooldownSSEErrorReturns429|TestProxy_StreamTimeoutDoesNotRetryAfterResponseCommit|TestReliabilityClientCancellationDoesNotRetryOrCool|TestCredentialLifecycleRestartRecoversDurablePendingPair|TestCredentialLifecycleUnknownExchangeNeverReplaysAfterRestart|TestSyncManagerRestoreTable_DestinationWriteFailureRollsBack|TestFirstByteTimeout_StreamingResponseBodyDelayed)$' -count=1 -v
```

## 本次记录

2026-12-08本机观测详见 [G03验证记录](../research/2026-12-08/G03-verification.md)。旧报告保留为历史，最终工具版本重跑后单独列出。后续产品修改使用相同profile与计时口径比较，同时注明构建和工具摘要的变化；发现手机首屏信息过多等问题保留到对应U任务处理，不通过删除数据美化成绩。
