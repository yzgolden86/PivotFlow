# L08 请求缓存收益与场景扩展验证记录

日期：2026-12-13。范围：[设计](../../superpowers/specs/2026-12-13-l08-request-cache-savings-design.md)、[实施计划](../../superpowers/plans/2026-12-13-l08-request-cache-savings-plan.md)、[请求缓存说明](../../request-cache.md)、[产品总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

## 状态与交付

L08 已完成本地契约、后端、控制台、独立只读审查、定向回归、全仓门禁与合成浏览器验收，主线累计从 **34/40 更新为 35/40**。本轮未提交、推送、发布或访问真实上游；真实供应商账单、生产数据库/部署和长期观察边界保留在文末。

- 管理观察新增 `requests`、`eligible`、`saved_latency_ms`、`saved_cost_micro_usd` 及命中已知/未知分项；控制台严格校验分项与 `hits` 一致。
- `requests` 在进入缓存准入函数时计数；`eligible` 只在准入租约打开、路由选择成功且仍有令牌允许渠道后递增，`route_unavailable` 不会虚增适用比例。
- 首次成功填充冻结整条请求耗时与成本快照。填充耗时从请求进入代理处理的 `requestTrace.started` 算起，直到响应完整写回；不使用最后一次上游尝试时长。
- 只有缓存响应完整写出成功后才累计收益。取消、半写、权限失效、路由失效和结算准入失败只记录拒绝/绕过，不累计收益。
- 时延收益为“首次填充请求耗时 - 本次命中请求耗时”；只有至少 1 ms 的真实正收益才进入 `saved_latency_ms`。缺失、非正和亚毫秒收益进入未知命中，不显示为 `0 ms`。
- 金额收益使用首次填充时冻结的本地成本快照和来源倍率，不按命中时价目重算。未知价目、缺失用量、非法金额和按微美元四舍五入后为 0 的正金额进入未知；只有明确 `zero_price`/`local_free` 才显示已知零金额。
- 控制台新增“适用比例、避免时延、避免记账金额”三栏，明确这是当前进程的本地观察，不是历史账本或供应商账单；320、390、768、1440px 和短视口均通过无文档级横向溢出的浏览器检查。
- 命中保留原响应 ID、正文和 `usage`；可靠结算仍只记录一次客户端成功，不新增上游 token 或上游费用。
- 无状态 Responses 文本本轮明确不启用，继续以 `unsupported_endpoint` 绕过；语义缓存仍归 X04，不因本任务扩大默认缓存范围。

## 契约与不变量

- 精确缓存仍默认关闭，只接受客户端显式 `X-PivotFlow-Cache: use|refresh`；工具、会话状态、查询参数、编码、流式、协议转换、无身份和不支持端点继续绕过。
- 缓存键继续包含令牌身份、协议、路径、正文及语义请求头；不同令牌不能共用条目，权限/渠道重载继续使旧条目失效。
- `savings_latency_hits + savings_latency_unknown_hits == hits`，`savings_cost_hits + savings_cost_unknown_hits == hits`；控制台遇到不一致 DTO 会拒绝展示。
- 金额为本地记账口径的微美元整数，已知零必须来自明确零价或本地免费证据；未知价目不能成为 `$0.000000`。
- 进程重启后所有计数清零；面板数字不构成历史节省、财务凭证或未来调用免费承诺。

## 独立审查与 RED→GREEN

1. **适用比例提前计数（Important）：** 首轮审查发现 `eligible` 在 `beginRequestCache` 打开租约时就递增，随后路由不可用只记录 `route_unavailable`，会把无可用路由的请求算进适用比例。新增无路由回归先得到 `Requests:1 Eligible:1` 的 RED，再把计数移到路由选择成功且存在令牌允许渠道之后；GREEN 断言 `Eligible:0`、`route_unavailable>0` 且上游 0 次调用。证据：`evidence/l08-eligible-red.log`、`evidence/l08-eligible-green.log`。
2. **微美元文案边界（Minor）：** 原文档写成所有“小于 1 微美元”的正金额都未知，但实现使用微美元四舍五入。设计、实施计划、请求缓存说明和控制台未知原因已统一为“按微美元四舍五入后为 0”，与 `math.Round` 判定一致。
3. **路由不可用测试缺口（Minor）：** 增加 `TestL08RequestCacheRouteUnavailableIsObservedButNotEligible`，并收紧 HTTP 成功路径为恰好 2 个适用请求，锁定每个准入请求只计数一次。
4. **精度反例：** 既有 L08 目标测试覆盖亚毫秒、亚微美元、未知价目、非正收益、明确零价/本地免费、完整请求耗时、取消/半写不累计、命中不重复 token/金额/上游调用。

修复后再次由独立只读审查复核，Important 与两个 Minor 均关闭；审查未发现命中结算、完整写出或精度处理的其他阻断项。

## 最终门禁

| 检查 | 命令/证据 | 实际结果 |
| --- | --- | --- |
| 定向 Go | `go test -tags sonic ./internal/app -run 'TestL08\|TestRequestCache' -count=1 -json`；`evidence/go-targeted-final.json` | 1 包通过；**110 个测试动作通过、0 失败** |
| 全仓 Go | `go test -tags sonic ./... -count=1 -timeout=20m`；`evidence/go-all-final.log` | **40 包 ok / 0 失败**；5 个无测试文件，退出码 0 |
| Go 静态检查 | `go vet -tags sonic ./...`；`evidence/go-vet-final.log` | 退出码 0，无输出 |
| Go 构建 | `go build -tags sonic -o .tmp-l08-final.exe .`；`evidence/go-build-final.log` | 退出码 0；Windows 二进制 SHA-256 `A4AE533CC59FDC5034D92D55CDF98E9D0A840C1288C8004014E020C4BABB0952` |
| 控制台全量 | `npm test`；`evidence/console-final.log` | **735/735 通过 / 0 失败** |
| 类型检查 | `npm run typecheck`；`evidence/typecheck-final.log` | 退出码 0 |
| 控制台构建 | `npm run build`；`evidence/build-final.log` | 退出码 0；生成当前嵌入资源 |
| 合成浏览器 | 最终构建资源 + 本机 CDP Chromium；`evidence/browser-final.log`、`evidence/browser/result.json` | **17/17 场景通过**，0 个意外事件，服务正常关闭 |
| 差异检查 | `git diff --check`；`evidence/diff-check-final.log` | 退出码 0；仅既有 CRLF→LF 提示 |

全仓 Go 与后端构建针对最终生产代码完成；最后仅收紧测试断言，随后复跑定向 **110** 动作，0 失败。浏览器覆盖已知收益、未知收益不显示 `0 ms/$0.000000`、适用比例、历史缓存原因、清空/取消/超时恢复以及多视口布局。

## 证据摘要

- 全仓 Go 日志 SHA-256：`8F084D73FD4371EB88A393B124A6C5EEFCDEB7A6F8FCD8379F9AFFCF72553D78`
- 定向 Go JSON SHA-256：`C3BBF18C8340AF49AB1FDB3A120304C2BCBD396A913B6CC223D51550204E47A0`
- 控制台日志 SHA-256：`46EF03162E663A23A4ACAE4262A94DBD55CFF1BC1A732C664836796A26C8F360`
- 浏览器日志 SHA-256：`7A836540C6AF0D4FB67792C0CBC1F5F79D6576333F3DE6AF96A043701697C5D0`
- 浏览器结果 SHA-256：`0997E8CF51E63B90821E7CCAFD6F197B33BEA5454388A3809700982A2A8C6BB9`
- Go 构建日志 SHA-256：`B470C9ADB1D9DAC247249AB1D6E6470B06468B37FD509CCFFB773931AB64A527`
- Go vet 日志 SHA-256：`82DE0B3C576084ACDD96DD1440378F3ED118D07BE5FA36D53393FC7846B7565D`
- 适用比例 RED 日志 SHA-256：`5477A3E1A56F0DB5AA911608F8884535A793E588C45CB458ED1FF7778959F0D4`
- 适用比例 GREEN 日志 SHA-256：`A8D527E5626DEDB9D915A1F54D641F1BDAB95BBC9CFB70739B07652AE8890644`

## 源码摘要

| 文件 | SHA-256 |
| --- | --- |
| `internal/app/request_cache.go` | `04A3DC82F4360B064D3BFBC2BE1FB37D1B4709687C3D2C21210CC00AFD7B7C1C` |
| `internal/app/request_cache_http.go` | `347E4C014F54939E7A29218E51815ECFB0F9D7B397AD53F97DDAD41B76FFC09A` |
| `internal/app/proxy_handler.go` | `EA8CF41D3B2812CCF14AAF002F1D739100EC4B6B0F6053BD4197881D201B3BCC` |
| `internal/app/l08_request_cache_savings_test.go` | `00A34CB52B12A6513B793A337376B570721ED4B15C02738BE34C49313E999A17` |
| `console/src/pages/requestCache.ts` | `8270D84E52A12F52149FBA67F51F5BEE06BFBEE8501F26BDA70E6B4F39C0066F` |
| `console/src/pages/requestCacheSavings.ts` | `4828EE77FAD35B3739720262C3F6AC652562988303B5890CBA59ADDC499F1E18` |
| `console/src/pages/RequestCachePanel.tsx` | `91DCECE29866D26EE5196FC9048D668B7346BC54B7DCEBB57C904714740DCDF3` |
| `console/src/pages/requestCacheSavings.test.ts` | `C2159FC482DA985E4EEB70C98903B3A6B5EDDD19EA9B855B06315CD8428AE523` |
| `scripts/request_cache_smoke.py` | `89F9A3EAD9AA8F89FBC4598F18F20C9528F8C9FAC923D91F30A69DBA6B576992` |
| `docs/request-cache.md` | `D386C1854F9DBDD34DD85C79C89E4F592AAE01DA283DF51AC176F255ABC4E25C` |

## 浏览器证据

- `savings-evidence.jpg`（122,345 字节）：已知适用比例 60%、避免时延 480 ms、避免记账金额 `$0.002100`，分别带可核对命中数。
- `savings-evidence-unknown.jpg`（121,365 字节）：未知时延显示“未知”、未知金额显示“无法计价”，不伪造 `0 ms` 或 `$0.000000`。
- `responsive-320x900.jpg`、`responsive-390x844.jpg`、`responsive-768x1024.jpg`、`responsive-1440x900.jpg`、`responsive-short-390x480.jpg`：收益三栏在桌面、平板、手机和短视口按单列/自适应布局展示，无文档级横向溢出。
- 浏览器只访问本机静态资源和合成 `/admin/*` 接口；未读取真实凭据、未访问真实上游或外部服务。

## 无状态 Responses 评估

候选场景仍不启用。现有 Chat Completions 与 Anthropic Messages 校验器不能证明 Responses item/终态、`store`/`previous_response_id`、工具/会话隔离、`usage` 与计费安全的完整无状态子集；本轮没有真实 Responses 语料、CLI 调用和费用对账。因此保留 `unsupported_endpoint` 绕过，等单独立项固定身份、终止、工具/会话排除和账单解释后再评估，不以扩大缓存范围换命中率。

## 覆盖边界

- 收益是当前进程内的观察，不是历史累计、供应商账单或财务凭证；进程重启清零，不能用于结算或对账。
- 全仓门禁使用本地合成上游与 SQLite/现有测试夹具；未启动真实 MySQL/PostgreSQL，也未访问真实供应商、真实 CLI 或真实账单。
- 未执行生产部署、多活动实例、race、磁盘故障、200ms 网络矩阵、72 小时运行或 7 日现场观察。
- 浏览器使用最终构建资源与合成 API，不替代真实用户设备矩阵、触摸设备、200% 文字和真实数据库端到端演练。
- 语义缓存、无状态 Responses 文本和更复杂复用不在本轮启用范围；工具副作用与会话状态继续按原边界绕过。
