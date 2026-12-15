# L02 ACP 权限审批复验

2026-12-15，Asia/Shanghai。[总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)仍为 37/40。完整 CLI 报告（本地记录 `l02-cli-matrix/run-20261215T023201Z-acp-permission/report.json`）记录 **23/23 通过、0 失败**：34 条上游记录、11/11 工具回传、5/5 取消断连、23/23 进程树隔离、外部端点日志标记 0。测试只访问本机合成上游，本轮未改发布网关协议实现。旧沙箱批次的 22/22 记录继续保留在[沙箱与命令场景复验](L02-cli-matrix-sandbox-fix-verification.md)。

## 权限场景与实现

此前 ACP 测试客户端对任何 `session/request_permission` 返回 `cancelled`，且普通工具在只读沙箱内直接执行，没有实际触发权限请求。本轮在 `scripts/l02clis/` 增加专用权限用例：

1. `scripts/l02clis/matrix.go` 新增 `codex-acp-gateway-permission`（模型 `pf-codex-acp-permission-tool`，客户端固定 `codex-acp 2.13.0` + Codex `0.177.4`），仅该用例向测试客户端传 `--permission-mode approve`，并检查权限请求、审批选项、副作用文件、工具回传、上游数量和终态。
2. `scripts/l02clis/upstream.go` 的合成响应为该模型返回带 `sandbox_permissions: "require_escalated"` 和固定 justification 的 `exec_command`，执行写入 `pf-permission-output.txt` 的命令。Codex 以 `read-only` 启动，遇到显式升级要求才会发起 `session/request_permission`。
3. `scripts/l02clis/acp-client.mjs` 优先选择 `allow_once`，其次 `allow_always`，并记录请求中的全部选项和实际选择；其它用例默认仍取消权限请求。
4. `scripts/l02clis/main_test.go` 覆盖权限用例定义、升级参数、非零退出/解析错误反例、副作用文件缺失/错误值/正确值及普通工具参数不变。

## 负向与通过实证

| 运行 | 时间（UTC） | 结果 | 观察 |
| --- | --- | --- | --- |
| run-acp-permission-probe（本地记录 `l02-cli-matrix/run-acp-permission-probe/report.json`） | 02:30:07 至 02:30:21 | 0/1 失败 | 未带 `require_escalated`，Codex 在只读沙箱直接执行失败；`permissionRequests=0`、无 `pf-permission-output.txt`、9 项检查失败。该失败证据保留，不改写为通过。 |
| run-acp-permission-probe2（本地记录 `l02-cli-matrix/run-acp-permission-probe2/report.json`） | 02:31:14 至 02:31:20 | 1/1 通过 | 1 个权限请求，选项含 `allow_once`、`allow_always`、`reject_once`，选择 `allow_once`，写入 `PF_PERMISSION_OK`，工具结果回传，`stopReason=end_turn`。 |
| 完整矩阵（本地记录 `l02-cli-matrix/run-20261215T023201Z-acp-permission/report.json`） | 02:32:06 至 02:33:45 | 23/23 通过 | 耗时 99.413 秒；34 条上游、11/11 工具、5/5 取消、23/23 进程树隔离、外部标记 0。 |

权限用例的结果文件（本地记录 `l02-cli-matrix/run-20261215T023201Z-acp-permission/cases/codex-acp-gateway-permission/acp-result.json`）记录 `permissionRequests` 1 条、选中 `allow_once`、`stopReason=end_turn` 且无错误；副作用文件（本地记录 `l02-cli-matrix/run-20261215T023201Z-acp-permission/cases/codex-acp-gateway-permission/pf-permission-output.txt`）内容为精确的 `PF_PERMISSION_OK`。app-server 日志（本地记录 `l02-cli-matrix/run-20261215T023201Z-acp-permission/cases/codex-acp-gateway-permission/codex-acp-logs/app-server.log`）记录 `item/commandExecution/requestApproval`。对应上游记录（本地记录 `l02-cli-matrix/run-20261215T023201Z-acp-permission/upstream/requests.jsonl`）第 19、20 条完成两回合，第二回合带回工具输出且 `tool_output_ok=true`。

## 完整矩阵结果

固定客户端为 Codex `0.177.4`、Claude Code `2.1.347`、codex-acp `2.13.0`（Node `22.23.4`）。23 个用例全部通过，0 失败：

| 场景 | 结果 | 说明 |
| --- | --- | --- |
| 文本 | 7/7 | 原生、跨协议和 ACP 均返回 `PF_OK` |
| Codex 读图 | 4/4 | 原生 Responses、ACP、转 Anthropic、转 Gemini 均回传正确 PNG |
| Claude Code 工具 | 3/3 | 原生 Messages、转 Responses、转 Gemini 均回传 `PF_TOOL_OK` |
| Codex 命令 | 4/4 | 原生 Responses、ACP 普通工具、ACP 权限审批、转 Anthropic 均成功回传工具结果 |
| 取消 | 5/5 | 进程级取消与 ACP `session/cancel` 均观察到上游断连 |

11 个工具用例全部记录 `tool_output_returned=true`，23 个用例均记录 `process_tree_isolation=true`，取消用例均记录 `client_disconnected_upstream=true`（报告摘要 `cancel_disconnected=true`）。权限审批用例额外通过 `acp_permission_requested`、`acp_permission_approved`、`acp_permission_allow_option`、`permission_side_effect` 等检查。

## 证据与门禁

工作树基于 `42347b3e273311271c5a80792831531ad2866ab1`，包含未提交改动。服务二进制为 `.superpowers/g02-gemini-tools-20261215/dist/pivotflow-windows-amd64.exe`，SHA-256 `69fe64546aaf9c18ee67b7b0f60a97e533b3190df985f4567c569b342ce6ffaf`；Runner SHA-256 `bbaf7f966e2a5f5e2f46ffc83d812fc8ca7e07f7bb60a3d6e229792472075d9d`；报告文件 SHA-256 `F1F55E62088C56059D37AB388E07D1BE2D16798390F2E9B4AABF7AA4C7BDDACB`。

| 检查 | 实测 | 本机记录 |
| --- | --- | --- |
| 定向 Go 测试 | `go test -tags sonic -mod=readonly ./scripts/l02clis -count=1` 通过 | `.superpowers/l02-acp-permission-20261215/final-go-test.log` |
| 定向 vet | `go vet -tags sonic -mod=readonly ./scripts/l02clis` 退出 0 | `.superpowers/l02-acp-permission-20261215/final-go-vet.log` |
| Node 语法 | `node --check scripts/l02clis/acp-client.mjs` 退出 0 | `.superpowers/l02-acp-permission-20261215/final-node-check.log` |
| gofmt | 修改的三个 Go 文件无差异输出 | 命令直接检查 |
| 完整 CLI 矩阵 | 23/23、34 上游、11/11 工具、5/5 取消、23/23 隔离、0 外部标记 | report.json（本地记录 `l02-cli-matrix/run-20261215T023201Z-acp-permission/report.json`） |

本轮只改 `scripts/l02clis/` 测试夹具与校验逻辑，未重跑全仓 Go；此前沙箱批次的全仓 Go 7,176 通过、7 跳过、0 失败结果保留在[原验证记录](L02-cli-matrix-sandbox-fix-verification.md)，不被本轮覆盖。未触碰运行中的 O08 长测或 G02 后台任务。

## 未覆盖边界

- 仅合成 loopback 上游；不证明真实提供商、凭证、计费、数据库、部署或发布。
- 测试客户端在专用用例通过 `--permission-mode approve` 优先选择 `allow_once`（本次实际选中），证明 ACP 协议层的请求、审批响应、工具执行与上游回传，不证明真实桌面/IDE 的权限交互语义、拒绝/取消分支或其它权限模式。
- 仅固定 `codex-acp 2.13.0`、Codex `0.177.4` 与 Node `22.23.4`；其它 ACP 客户端、版本、传输、TUI/app-server、CLI 非流式行为与包级网络出口未覆盖。
- `codex-acp` 仍会额外发起固定 `gpt-5.6-luna` 的内部标题生成请求并被 403 拒绝后重试，主回合不受影响；该请求不属于矩阵契约。
- L02 整体仍不勾选，主线保持 37/40。
