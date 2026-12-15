# L02 固定版本真实 CLI 矩阵验证

> 2026-12-15 更正。历史 CLI 检查会在工具参数中匹配输出标记。下文的原始计数和运行文件按历史保留。Codex 与 ACP 命令工具均返回缺少 `cmd` 的解析错误，旧报告不能证明执行成功。详见[逐轮复核和新矩阵](../2026-12-15/L02-tool-result-verification.md)。

2026-12-13，Asia/Shanghai。关联[主账本](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)、[固定快照合同审计](../2026-12-11/L02-existing-protocol-contract-audit.md)、[重放语料验证](../2026-12-11/L02-replay-corpus-verification.md)。本文件保留 Codex `0.177.3`、`0.177.4` 与 Claude `2.1.346` 的既有 10 用例矩阵，并记录 `codex-acp 2.13.0` 和 Codex `0.177.4` 的 gateway 文本、工具和协议级取消子批。

## 结论

最新完整运行目录：

```text
docs/research/2026-12-13/l02-cli-matrix/run-20261213T035956Z
```

| 项目 | 结果 |
| --- | --- |
| 状态 | 原始报告 `passed`，复核发现 3 项误报 |
| CLI 用例 | 可确认 10/13 |
| 上游记录 | 18 条 |
| 工具第二回合 | 2/5 返回有效 `PF_TOOL_OK`，3 项缺 `cmd` |
| 取消 | 3/3 上游均观察到 `client_disconnected=true` |
| 进程树隔离 | 13/13 条用例均为 `true` |
| 外部端点日志标记 | 0 |
| 墙钟耗时 | 31.593 秒 |
| 源码提交 | `42347b3e273311271c5a80792831531ad2866ab1` |
| 工作树 | dirty |
| Codex CLI | `codex-cli 0.177.4` |
| Claude CLI | `2.1.346 (Claude Code)` |
| Node | `v22.23.4` |
| codex-acp | `2.13.0` |
| Runner SHA-256 | `64a17252fdc0cdea94584fe51e35cb744afd8d214f14a41b4e36c4eb2a8686b6` |
| Service SHA-256 | `6763a7b08bee99c54291bde058c8bfeda8b1bbd9008673fe39c62be378514503` |
| Report SHA-256 | `8DB225FB1BA8E721CFFF4EFFCA10B90FB24A8F237B69E7A848779FEC18E35188` |
| Upstream requests SHA-256 | `A7B3F9E83BEBBA0894B7E9B9A4F0033B4A6807919D3739A729B63352B2B6EECF` |

ACP 文本定向运行（只含 `codex-acp-gateway-text`）为 1/1 通过、1 条上游记录，目录：

```text
docs/research/2026-12-13/l02-cli-matrix/run-20261213T034127Z
```

该目录的 Report SHA-256 为 `8429beea77c3b156dd0e6992c0ac1e8574b7f2919525dad10a154d46b7ff675f`，Upstream requests SHA-256 为 `d2b6949147f6d348f14debd914e542619ec5ac8e7080348b16be682a16286ed2`。

ACP 工具定向运行为 1/1 通过、2 条上游记录，目录：

```text
docs/research/2026-12-13/l02-cli-matrix/run-20261213T035938Z
```

ACP 协议级取消定向运行为 1/1 通过、1 条上游记录，目录：

```text
docs/research/2026-12-13/l02-cli-matrix/run-20261213T035919Z
```

首次 `run-20261213T035824Z` 因未触发权限请求而判失败。复核发现工具参数也有错误。保留失败目录。

ACP 并入前的两轮正式运行保留在：

```text
docs/research/2026-12-13/l02-cli-matrix/run-20261213T025854Z
docs/research/2026-12-13/l02-cli-matrix/run-20261213T021831Z
```

两个目录分别固定 Codex `0.177.4` 与 `0.177.3`，均配合 Claude `2.1.346`，均为 10/10 通过、14 条上游记录、4/4 工具回传、2/2 取消断连、外部标记 0；Runner SHA 为旧的 `feed9b51…`，Service SHA 仍为 `6763a7b0…`。它们不是同一目录的改写，也不是只更换版本字符串后推断结果。

## 覆盖矩阵

| 用例 | 客户端 | 上游路径 | 请求数 | 结果 |
| --- | --- | --- | ---: | --- |
| `codex-native-responses-text` | Codex | `/v1/responses` | 1 | 文本 `PF_OK` |
| `codex-acp-gateway-text` | codex-acp | `/v1/responses` | 1 | gateway auth、`stopReason=end_turn`、文本含 `PF_OK` |
| `codex-acp-gateway-tool` | codex-acp | `/v1/responses` | 2 | 误报，实际返回参数解析错误 |
| `codex-acp-gateway-cancel` | codex-acp | `/v1/responses` | 1 | `session/cancel`、`stopReason=cancelled`、上游断连 |
| `claude-native-messages-text` | Claude | `/v1/messages` | 1 | 文本 `PF_OK` |
| `claude-cross-responses-text` | Claude | `/v1/responses` | 1 | Claude Messages → Responses |
| `codex-cross-anthropic-text` | Codex | `/v1/messages` | 1 | Codex Responses → Anthropic Messages |
| `codex-native-responses-tool` | Codex | `/v1/responses` | 2 | 误报，实际返回参数解析错误 |
| `claude-native-messages-tool` | Claude | `/v1/messages` | 2 | 原生工具第二回合 |
| `claude-cross-responses-tool` | Claude | `/v1/responses` | 2 | 跨协议工具第二回合 |
| `codex-cross-anthropic-tool` | Codex | `/v1/messages` | 2 | 误报，实际返回参数解析错误 |
| `codex-native-responses-cancel` | Codex | `/v1/responses` | 1 | 进程级取消与上游断连 |
| `claude-native-messages-cancel` | Claude | `/v1/messages` | 1 | 进程级取消与上游断连 |

所有非取消用例均观察到 SSE 上游请求、HTTP 200 和完整结束；工具用例的第二回合 body 均包含 `PF_TOOL_OK`。取消用例的上游记录均未完成 45 秒心跳循环，而是先观察到客户端断连；ACP 取消由测试客户端发送协议通知，不通过杀进程触发。ACP 文本输出包含一条模型元数据 fallback 警告，但实际文本包含 `PF_OK`，且 `stopReason=end_turn`。

## 运行入口与隔离

新增默认入口：

```powershell
.\scripts\l02-cli-matrix.ps1
```

启动器会隔离 Go 构建缓存、临时目录、`CODEX_HOME`、`CLAUDE_CONFIG_DIR`、临时 SQLite、计费/站点结果 journal 与模型目录缓存。未传 `-Output` 时，运行器按 UTC 时间创建：

```text
docs/research/<yyyy-MM-dd>/l02-cli-matrix/run-<UTC时间戳>
```

可用参数包括 `-Output`、`-ServiceBinary`、`-CodexBinary`、`-ClaudeBinary`、`-CodexACP`、`-ACPSDK`、`-CodexPath`、`-ACPScript`、`-CaseTimeout` 和 `-Cases`。后四个参数默认解析 `%APPDATA%\npm` 下的固定 adapter/SDK/Codex 路径，`-ACPScript` 默认指向 `scripts/l02clis/acp-client.mjs`。例如只重跑 ACP 文本、工具或取消用例：

```powershell
.\scripts\l02-cli-matrix.ps1 -Cases codex-acp-gateway-text -CaseTimeout 3m
.\scripts\l02-cli-matrix.ps1 -Cases codex-acp-gateway-tool -CaseTimeout 3m
.\scripts\l02-cli-matrix.ps1 -Cases codex-acp-gateway-cancel -CaseTimeout 3m
.\scripts\l02-cli-matrix.ps1 -CaseTimeout 3m
```

服务首次启动前已持久化以下设置并由管理员接口复核：

```text
model_catalog_sync_interval_hours=0
channel_check_interval_hours=0
auto_update_interval_hours=0
```

上游为进程内合成 loopback，只接受本次随机生成的凭证；不访问真实提供商、生产库、真实账单或发布环境。

## ACP 固定版本子批

新增的 `codex-acp-gateway-text`、`codex-acp-gateway-tool`、`codex-acp-gateway-cancel` 使用官方 ACP SDK stable 入口、固定 `@agentclientprotocol/codex-acp` `2.13.0` 和固定 Codex `0.177.4`：

```text
%APPDATA%\npm\node_modules\@agentclientprotocol\codex-acp\dist\index.js
%APPDATA%\npm\node_modules\@agentclientprotocol\codex-acp\node_modules\@agentclientprotocol\sdk\dist\v1\stable\acp.js
%APPDATA%\npm\node_modules\@openai\codex\node_modules\@openai\codex-win32-x64\vendor\x86_64-pc-windows-msvc\bin\codex.exe
```

客户端先声明 gateway capability，检查 adapter 广告 `gateway`，再以：

```json
{
  "methodId": "gateway",
  "_meta": {
    "gateway": {
      "baseUrl": "http://127.0.0.1:<port>/v1",
      "headers": { "Authorization": "Bearer <token>" },
      "providerName": "PivotFlow"
    }
  }
}
```

文本用例完成认证并创建 `session/new`，发送单文本 prompt；上游实际观察到一条 `POST /v1/responses` 流式请求，body 的 `model=pf-codex-acp-text`，HTTP 200 且完成。ACP 结果同时记录 `authMethods` 含 `gateway`、`stopReason=end_turn`、会话 ID 和实际文本；报告中的 `--api-key` 参数已脱敏为 `[REDACTED]`。

工具用例使用同一 gateway 认证和 `session/new`。第二回合请求体中的 `PF_TOOL_OK` 来自第一回合命令文本。实际 `function_call_output.output` 是解析错误，`PF_TOOL_DONE` 是合成上游误发的结束文本。没有观察到 `session/request_permission`。

取消用例在 prompt 发出后 1.5 秒由 ACP 客户端发送 `session/cancel`，不杀 CLI 进程；adapter 返回 `stopReason=cancelled`，上游观察到 `client_disconnected=true`，客户端进程正常退出。Native Codex 与 Claude 的两个取消用例仍是进程级终止，用于分别验证 CLI 包装器/进程树行为，不能与 ACP 协议级取消混写。

当前执行 harness 会拒绝 Node `spawn(..., { stdio: "pipe" })`（`EPERM`），因此测试侧增加一个仅用于 L02 的 loopback Go child broker：`scripts/l02clis/broker.go` 创建真实子进程和管道，`scripts/l02clis/child-process-broker.cjs` 在 Node 中保持标准 `stdin`/`stdout`/`stderr` 语义。`codex-acp` adapter 与 ACP SDK 均未修改。broker 只负责启动 adapter，桥接环境中的 `ACP_BROKER_URL` 与 `ACP_BROKER_TOKEN` 会在传给子进程前剔除；adapter 再自行启动 Codex。最终运行日志只记录本次 adapter 的 spawn PID，未发现本次 spawn 的残留 PID。该桥接仍是当前 harness 的边界，不证明其它 ACP 客户端/传输或真实网络出口。

该限制的首跑失败证据保留在 `run-20261213T032227Z`（以及同一限制下保留的 `run-20261213T032642Z`、`run-20261213T032833Z`、`run-20261213T032926Z`），未删除、未改写为通过。

## 进程树取消的真实修复

第一次用新启动器重跑时，8 条普通用例通过，两条取消用例失败。失败目录保留为：

```text
docs/research/2026-12-13/l02-cli-matrix/run-20261213T021441Z
```

真实观察：

- Codex 与 Claude 的 `cmd` 包装器在 `taskkill /T /F` 后先退出，遗留的 Node/CLI 子进程仍持有上游连接。
- 两条取消用例各等待约 22.8 秒，上游请求数在报告中仍为 0，未观察到断连。
- 失败运行后确认并清理了本次用例遗留的 Node/Codex/Claude PID；没有把失败改写成通过。

修复改用 Windows Job Object：CLI 以挂起方式启动，先加入带 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 的作业对象，再恢复执行；取消时终止整个作业，关闭句柄仍会清理任何残余后代。新增 `TestProcessTreeKillTerminatesDescendants` 实际启动 `cmd.exe → ping.exe`，验证作业终止后子进程不再存活。

修复后 Codex `0.177.3` 与 `0.177.4` 两次正式运行均 10/10 通过；失败目录、两个正式目录和修复前后不同的 Runner SHA 均保留。ACP 子批仍由同一个 Windows Job Object 启停客户端；adapter/Codex 由测试侧 broker 启动，broker 日志和运行后进程扫描未发现本次 PID 残留。

## 验证命令

```powershell
$env:GOPROXY='off'; $env:GOSUMDB='off'; $env:GOTOOLCHAIN='local'
$env:GOCACHE='..\.tmp-o08-go-cache'
$env:GOTMPDIR='..\.tmp-o08-go-tmp'
go test -tags sonic ./scripts/l02clis -count=1
go vet -tags sonic ./scripts/l02clis
```

定向进程树回归、ACP 结果解析/桥接路径与报告参数脱敏测试通过，`go vet` 退出 0。正式矩阵：

```powershell
.\scripts\l02-cli-matrix.ps1 -Cases codex-acp-gateway-text -CaseTimeout 3m
.\scripts\l02-cli-matrix.ps1 -CaseTimeout 3m
```

证据中包含每个 case 的 CLI 参数、退出码、上游请求、SSE 事件、断连状态、耗时、ACP 结果与文件摘要；`report.json` 中的 `--api-key` 已脱敏。

## 观察事实

Codex `0.177.3` 与 `0.177.4` 两次运行的 `--version` 分别为对应版本，但前四个文本用例的上游 `User-Agent` 均为：

```text
codex-tui/0.146.0 (Mac OS 26.5.0; arm64) iTerm.app/3.6.10 (codex-tui; 0.146.0)
```

`0.177.3` 运行的工具与取消用例上游 `User-Agent` 为：

```text
codex_exec/0.177.3 (Windows 10.0.26300; x86_64) dumb (codex_exec; 0.177.3)
```

`0.177.4` 运行的同类用例已同步为：

```text
codex_exec/0.177.4 (Windows 10.0.26300; x86_64) dumb (codex_exec; 0.177.4)
```

Claude 上游 `User-Agent` 与版本一致：

```text
claude-cli/2.1.346 (external, sdk-cli)
```

文本用例的 `codex-tui/0.146.0` UA 在两个 Codex CLI 版本下均未变化，而工具/取消用例的 `codex_exec` UA 随 CLI 版本更新。该差异是实际观察，不影响两次 10/10 通过；后续真实兼容矩阵必须继续按客户端/版本/传输面分别记录，不能把 `--version` 字符串当作全部兼容证明。

ACP 子批的实际观察：

- adapter 广告 `api-key` 与 `gateway` 两种认证方式；gateway 认证明细被接受，文本用例 `stopReason=end_turn`，主文本包含 `PF_OK`。
- 工具用例产生 2 条 `/v1/responses` 上游请求，第二条包含 `PF_TOOL_OK`，最终文本包含 `PF_TOOL_DONE`，`stopReason=end_turn`；权限请求计数为 0，不能外推为所有 ACP 权限模式已验证。
- 取消用例由客户端发送 `session/cancel`，得到 `stopReason=cancelled`，上游先观察到断连；该结果只证明本 adapter/版本在 loopback 合成场景下的协议取消传播。
- 文本前置 warning 为 Codex 对 `pf-codex-acp-text` 缺少模型元数据的 fallback 提示，不影响主回合；`currentModelId` 为空，未将其当作模型选择证明。
- 工具的固定 `cmd.exe /c echo` 由 Codex 合成沙箱直接执行；没有把自动审批分支未触发写成已通过。
- adapter 的标题生成器在 bundle 中固定 `TITLE_MODEL="gpt-5.6-luna"`，该额外 turn 被 PivotFlow token 的模型白名单以 403 拒绝；adapter 记录重连事件后仍完成主 turn。该观察不改变 ACP 主文本用例的通过结论，但说明标题生成模型尚未纳入本子批契约。
- ACP 上游 `User-Agent` 仍为文本用例的 `codex-tui/0.146.0`；不能据此推断 adapter 或 Codex 的完整版本行为。

## 未完成边界

- 只覆盖本机固定 Codex/Claude CLI，不覆盖其它固定版本、Gemini CLI（本机未安装）、其它 SDK 或客户端。
- 上游是合成 loopback，不证明真实提供商接受性、真实认证、真实错误原文或真实账单。
- 不覆盖 WebSocket、TUI/app-server、严格非流式 CLI、重连后的续传或输出开始后的禁止重放。
- Native Codex/Claude 取消只证明进程级终止向上游传播断连；ACP 取消证明 `session/cancel` 在本 adapter 中传播为 `stopReason=cancelled` 和上游断连。两者都不证明 Esc/Ctrl+C 的 UI 语义或用户侧取消体验。
- 没有包级/进程级网络出口抓包证明；只记录本地端点隔离、环境变量白名单和外部标记扫描。
- 没有真实部署、生产数据库、发布、长期观察或 7 日运行证据。

- ACP 只覆盖 `codex-acp 2.13.0` + 固定 Codex `0.177.4` 的 gateway 文本、固定工具回环和协议级取消；未覆盖权限请求被实际触发、session resume、其它 ACP 客户端/传输、标题生成模型契约或真实网络出口。
- 当前 harness 的 Node pipe 限制通过测试侧 loopback Go broker 规避；该路径已验证本次 adapter 启动、环境清理与进程清理，但不等价于对任意生产 ACP stdio 传输的认证。

ACP gateway 文本和协议级取消有实测记录。命令工具验收待补，当前结果以[更正记录](../2026-12-15/L02-tool-result-verification.md)为准。主账本仍为 37/40。
