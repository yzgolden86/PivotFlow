# L04 请求证据与路由质量验证记录

日期：2026-12-13。范围：[设计](../../superpowers/specs/2026-12-13-l04-request-quality-design.md)、[实施计划](../../superpowers/plans/2026-12-13-l04-request-quality-plan.md)、[请求历史说明](../../request-history.md)、[产品总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

## 状态与交付

L04 已完成本地契约、后端、存储、控制台、独立审查、定向回归、全仓门禁与合成浏览器验收，主线累计从 **31/40 更新为 32/40**。本轮未提交、推送、发布或访问真实上游；真实 MySQL/PostgreSQL、生产部署和长期观察边界保留在文末。

- 新请求保存标量质量证据：`quality_version=1`、首个真实上游尝试结果、尝试维度 `401`／`429`／超时计数、最终成功上游 TTFB 和客户端 TTFT。
- 旧行增量迁移后保持 `quality_version=0`，首试、错误分类和分位数均为未知；不能由默认零值推断健康。
- 计数使用 `started_at` 范围索引和标量 `CASE/SUM`，不展开 `attempts_json`；时间线超过 128 条后计数仍准确。
- 分位数最多读取最近 2000 行，模型×协议最多返回 12 组；`latency.truncated` 与 `groups_truncated` 明确标识上限。
- 新增管理员和 Token 自助只读接口：`GET /admin/request-traces/quality`、`GET /dashboard/request-traces/quality`，复用列表/统计的范围、搜索、结果、令牌、精确模型、精确协议与失败尝试过滤。
- 控制台「请求质量」独立加载、自动刷新、失败重试，显示首试、救回、最终失败/取消、401/429/超时、缓存/零上游和成功延迟分位数。
- 组行以键盘或点击应用精确模型与协议，保留当前时间范围和令牌；同范围上游日志链接保留可见范围。手机端默认折叠详情，先保留实际请求列表。

## 口径与证据

- **首试成功/失败/取消/零上游**：只取首个真实上游尝试。本地 Key、渠道、并发或协议候选跳过不进入上游尝试分母。
- **故障救回**：只统计首试为 `error` 或 `capability`、最终结果为成功的客户端请求。一次 `401 → 200` 仍是一个客户请求、两个上游尝试。
- **401/429/超时**：只统计 `Upstream=true` 的真实尝试；本地跳过即使内部状态为 429 也不计入。状态 `408/504/598` 或固定原因 `first_byte_timeout` 归为超时。
- **成功总时延**：最终客户端成功请求从处理器/回合执行器开始到完成。
- **上游 TTFB**：最终成功上游尝试读到首个响应体字节或流事件的耗时；缓存命中没有 TTFB 样本。
- **客户端 TTFT**：网关写出首个非空响应体或事件的时间；HTTP、缓存写出和 Responses WebSocket 分别记录。
- **旧记录组**：旧行仍可形成模型×协议组，但 `known_requests=0`，成功率和延迟显示 `—`，不会被解释成健康样本。

## 独立审查与 RED→GREEN

1. **上游 TTFB 丢失（Important）**：首轮 app 集成测试得到 `latency evidence ttfb=0 ttft=0.004407`。非流式成功路径未触发 trace 读回调；现从 `proxyResult.firstByteTime` 回填，缺失时再使用 `fwResult.FirstByteTime`，目标测试转绿。
2. **救回口径过宽（Important）**：原查询用“存在任意失败尝试”判定救回，会把更早成功后又有失败、最终仍成功的异常序列误算。现严格要求 `first_upstream_outcome IN ('error','capability')` 且最终成功，并新增回归。
3. **TTFB 残留（Important）**：多次成功尝试中，后一次没有首字节样本时可能沿用更早成功值。现每次成功都覆盖为当次值（允许 0 表示无样本），并新增回归。
4. **移动端首屏回退（Important）**：390px 下完整质量面板会把请求列表推到一屏之外。现手机端默认只显示质量摘要和“查看详情”，由原生按钮/键盘展开；桌面保持完整展示。
5. **旧记录浏览器夹具不一致（Minor）**：合成 legacy 响应原先返回空组，与后端“旧组保留但 known=0”不一致。现夹具和断言覆盖真实行为：组存在、`0 已知`、成功率为 `—`。

审查未发现质量接口泄露渠道、Key、URL 或实际上游模型；Token 身份在过滤解析后强制覆盖，组行只包含请求模型与客户端协议。

## 最终门禁

| 检查 | 命令/证据 | 实际结果 |
| --- | --- | --- |
| 定向 Go | `go test -tags sonic ./internal/model ./internal/storage ./internal/app -run 'L04\|RequestTrace' -count=1 -json`；`evidence/go-targeted-final.json` | 3 包通过；68 个测试动作通过、0 失败 |
| 全仓 Go | `go test -tags sonic ./... -count=1 -timeout=20m`；`evidence/go-all-final.log` | **40 包 ok / 0 失败**，退出码 0 |
| Go 静态检查 | `go vet -tags sonic ./...`；`evidence/go-vet-final.log` | 退出码 0，无输出 |
| Go 构建 | `go build -tags sonic -o .tmp-l04-final.exe .`；`evidence/go-build-final.log` | 退出码 0；Windows 二进制 SHA-256 `1BEE4E8ABF00B3974E28DCAE6DAB4B4998D0A2832A75D935218B55CF09F47B60` |
| 控制台全量 | `npm test`；`evidence/console-final.log` | **726/726 通过 / 0 失败** |
| 类型检查 | `npm run typecheck`；`evidence/typecheck-final.log` | 退出码 0 |
| 控制台构建 | `npm run build`；`evidence/build-final.log` | 退出码 0；生成当前嵌入资源 |
| 合成浏览器 | 已构建资源 + 本机 CDP Chromium；`evidence/browser-cdp-smoke.mjs`、`evidence/browser-final.log` | **5/5 场景通过**：ready、legacy、empty、independent error、mobile；含键盘 Enter 组筛选、手机折叠/展开、局部横向滚动与无文档级溢出 |
| Python 脚本语法 | `python -m py_compile scripts/l04_request_quality_smoke.py scripts/console_history_smoke.py` | 退出码 0 |
| 差异检查 | `git diff --check` | 退出码 0；仅既有 CRLF→LF 提示 |

最终全仓 Go 日志 SHA-256：`37E9FA9E8D0EEBE12BD3163AB371794DB3B0BC71283270849DCAD9973EDD9CB2`。定向 Go 日志 SHA-256：`600950334F06AAC67B72B6833456ECC2064186BC544E476ADFEC8EF32C961E46`。控制台日志 SHA-256：`E87C85A5D2F4798A30246DECCA6491A740DD87168D7B954738A5DF3C14D25D0F`。浏览器日志 SHA-256：`39B2715A5012CBECCAB9E70AA2A80BE1D3F1B545DE881373B063D5AA39B4965E`。

## 源码摘要

| 文件 | SHA-256 |
| --- | --- |
| `internal/model/request_trace.go` | `633E59E98BB958910EBB673C1EFE66D3650244789536CC7A55BDA365923FDFE0` |
| `internal/storage/sql/request_trace.go` | `A6B9255AE8383E4AF32BF8E16D7A5743A561B948F30FC2FAB5B840055CE69DD0` |
| `internal/storage/migrate_columns.go` | `22E20925C35FF9E9E9713445A1B4D4532F30EE02EB63548AE2FA9E450C8397A2` |
| `internal/app/admin_request_traces.go` | `260D18AC5FF417110DCD1D2B326CD1D97D6C5F49CD59A5D8EBBC75DCC8F5ACDA` |
| `internal/app/request_trace.go` | `F096391C7FE20E7936A64587EDF70630BB088F3A184027E68A08A5822F466BE9` |
| `console/src/pages/RequestHistoryView.tsx` | `94EDC35AFBD07C9E1FE2CE043E84D8BF100D303ADC10EF727650FE271A09598E` |
| `console/src/pages/requestQuality.ts` | `E1668D3579AFD380E6A4605966F6067330D270AE72700FF55AA64A81BE9A7AD8` |
| `console/src/requestHistoryPresentation.css` | `147B9749FA9F66CC5BB455B568C3681837D09490E64048F7A0741F29B85787F6` |
| `scripts/l04_request_quality_smoke.py` | `CD7BE9401E225C6776777D61B3C1B37C1CFB2EB3A81FB5917B62862818DBF35D` |

## 浏览器证据

- `quality-desktop.jpg`：1440px 本周范围、令牌筛选、质量组键盘筛选后的桌面视图。
- `quality-mobile-collapsed.jpg`：390px 深色触屏，质量详情默认折叠，请求列表紧随摘要。
- `quality-mobile-expanded.jpg`：展开质量详情后的单列指标、延迟卡和组表局部横向滚动。
- 浏览器请求只访问本机静态服务器和合成 `/admin/request-traces*`、日志与令牌接口；未访问真实上游或外部服务。

## 覆盖边界

- 旧请求不会回填首试、错误分类或延迟；部署前已保存的历史质量仍为未知。
- 请求历史是可降级观测。队列满、写失败或刷盘前退出可能丢记录，质量聚合不能替代计费 journal。
- 本次真实数据库门禁为 SQLite，包括旧表增量迁移与读取；MySQL/PostgreSQL 路径仅做 SQL/迁移代码审查和现有跨方言测试，未启动真实实例。
- 本机 Python Playwright 启动受环境限制；实际浏览器场景由等价 CDP Chromium 脚本执行，Python 提交脚本通过语法检查但未以自身 launcher 运行。
- 未执行真实上游、生产数据库、部署、race、200ms 网络矩阵或长期观察；这些边界不由本地合成通过替代。
