# L02 固定 CLI 沙箱与命令场景复验

2026-12-15，Asia/Shanghai。[总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)仍为 37/40。完整 CLI 报告（本地记录 `l02-cli-matrix/run-sandbox-fix/report.json`）记录 **22/22 通过、0 失败**：32 条上游记录、10/10 工具回传、5/5 取消断连、22/22 进程树隔离、外部端点日志标记 0。测试只访问本机合成上游。此前 [19/22 中间结果](L02-tool-result-verification.md)保留原记录。

## 三处根因与修复

1. **隔离 `CODEX_HOME` 未启用 Windows 沙箱。** Codex 日志记录 `Windows sandbox selection: disabled`，直接运行的 Codex 返回 `blocked by policy`；ACP 因无法判定只读命令，发起 `commandExecution/requestApproval`。宿主机执行 `codex sandbox -P :read-only ...` 可正常运行，说明不是系统沙箱能力缺失。`scripts/l02clis/cli.go` 的 `writeCodexConfig` 与 `scripts/l02clis/matrix.go` 的 `writeCodexACPConfig` 在 Windows 下为隔离配置写入 `[windows] sandbox = "unelevated"`；ACP 初始模式改为 `read-only`。
2. **测试解析器过严。** 实际命令成功执行并返回 `PF_TOOL_OK`，但 Windows PowerShell profile 警告出现在 `Output:` 信封中。`scripts/l02clis/upstream.go` 现在接受纯 `PF_TOOL_OK`，或执行信封包含 `Process exited with code 0` 且最后一个非空行恰为 `PF_TOOL_OK`；非零退出及成功结果后追加文本继续拒绝。
3. **Gemini 工具参数检查硬编码键名。** Codex `exec_command` 使用 `cmd`，Claude `Bash` 使用 `command`。新增的 `toolArgumentsMatch()` 按实际客户端和模型精确校验参数，`scripts/l02clis/gemini.go` 同步采用；`main_test.go` 与 `gemini_test.go` 增加参数配对、profile 噪声、末尾追加内容等反例与回归。

ACP 测试客户端仍对任何权限请求返回 `cancelled`，没有加入宽泛自动审批。本轮修改集中在 `scripts/l02clis/` 隔离配置与检查器，不改发布网关协议实现。

## 完整矩阵结果

固定客户端为 Codex `0.177.4`、Claude Code `2.1.347`（上一轮为 `2.1.346`）、codex-acp `2.13.0`。运行时间为 `2026-12-15T01:36:11Z` 至 `2026-12-15T01:37:27Z`，耗时 76.184 秒。22 个用例定义（本地记录 `l02-cli-matrix/run-sandbox-fix/manifest.json`）与32 条上游记录（本地记录 `l02-cli-matrix/run-sandbox-fix/upstream/requests.jsonl`）可按模型和请求 ID 核对。

| 场景 | 结果 | 说明 |
| --- | --- | --- |
| 文本 | 7/7 | 原生、跨协议和 ACP 均返回 `PF_OK` |
| Codex 读图 | 4/4 | 原生 Responses、ACP、转 Anthropic、转 Gemini 均回传正确 PNG |
| Claude Code 工具 | 3/3 | 原生 Messages、转 Responses、转 Gemini 均回传 `PF_TOOL_OK` |
| Codex 命令 | 3/3 | 原生 Responses、ACP、转 Anthropic 均执行命令并回传 `PF_TOOL_OK` |
| 取消 | 5/5 | 进程级取消与 ACP `session/cancel` 均观察到上游断连 |

10 个工具用例全部记录 `tool_output_returned=true`。Gemini 六项包含 Codex 与 Claude Code 的文本、工具、取消，对应上游请求均带 `alt=sse`。取消用例均记录 `client_disconnected_upstream=true`（报告摘要 `cancel_disconnected=true`）；该检查不证明 Esc/Ctrl+C 界面语义。

## 全仓门禁与证据

工作树基于 `42347b3e273311271c5a80792831531ad2866ab1`，包含未提交改动。服务二进制为 `.superpowers/g02-gemini-tools-20261215/dist/pivotflow-windows-amd64.exe`，SHA-256 `69fe64546aaf9c18ee67b7b0f60a97e533b3190df985f4567c569b342ce6ffaf`；Runner SHA-256 `2b4b4c5fce5f32adeebedc2ff59d5152007781f2967f35eba805c766a289c358`。证据根目录为 `.superpowers/g02-gemini-tools-20261215/`，完整运行日志为 `cli-matrix-sandbox-fix.log`。

| 检查 | 实测 | 本机记录 |
| --- | --- | --- |
| 全仓 Go | `go test -p 2 -tags sonic ./... -count=1 -timeout=25m -json`：7,176 通过、7 跳过、0 失败；43 个包通过、5 个无测试包；stderr 为空 | `go-all-current.jsonl` |
| 全仓 vet | `go vet -p 2 -tags sonic ./...` 退出 0，无输出 | `go-vet-current.log` |
| 固定 CLI 矩阵 | 22/22 通过，32 条上游，10/10 工具，5/5 取消，22/22 进程树隔离，外部端点日志标记 0 | report.json（本地记录 `l02-cli-matrix/run-sandbox-fix/report.json`） |
| 回归用例 | 隔离配置、profile 噪声解析、Codex/Claude 工具参数配对及末尾追加反例通过 | `.superpowers/g02-gemini-tools-20261215/cli-units.log` |

## 未覆盖边界

- 仅合成 loopback 上游；不证明真实提供商、凭证、计费、数据库、部署或发布。
- 仅固定本地客户端版本；其它版本与真实提供商接受性未验证。
- ACP 使用官方 SDK 与固定的 `codex-acp 2.13.0` adapter；Node 直接管道 spawn 被当前 harness 阻挡，测试侧通过 loopback Go broker 透明桥接。adapter 未修改，其它 ACP 客户端与传输未覆盖。
- ACP 测试客户端取消权限请求，合成上游不执行审批决策，因此没有证明真实权限审批流。
- 不声称 CLI 非流式行为；跨协议工具调用仅覆盖明确列出的通过场景。
- 不声称包级网络出口；只记录本机端点隔离和进程配置，外部端点日志标记 0 不能替代包级抓包证明。
- `codex-acp` 仍会额外发起内部标题生成请求，模型为 `gpt-5.6-luna`；该请求被 token 白名单以 403 拒绝并重试 5 次，主回合继续完成。该请求不属于矩阵契约，见 app-server.log（本地记录 `l02-cli-matrix/run-sandbox-fix/cases/codex-acp-gateway-tool/codex-acp-logs/app-server.log`）。

本轮未运行 Docker 镜像构建/运行、托管五平台传递或正式发布；L02 与 G02 均不因此勾选。
