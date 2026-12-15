# 2026-12-14 L02 协议、传输与固定 CLI 续验

日期：2026-12-14，Asia/Shanghai。关联：[主账本](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)、固定版本 CLI 矩阵（本地记录 `l02-cli-matrix/run-20261214T-model-workspace/report.json`）、[本地预览](LOCAL-PREVIEW-verification.md)。本记录补充 2026-12-14 对最终本地二进制的协议、WebSocket、curl 和 Codex HTTP/WebSocket 传输回归；L02 整体仍不勾选，主线仍为 37/40。

## 结论

最终网关合同回归使用服务 SHA-256 `25aca5b024fa1aec2d5b147df706a73f04742da319db9abe58ff12390b1d2f8b`，工作树源码提交为 `42347b3e273311271c5a80792831531ad2866ab1` 且仍为 dirty。完整测试输出保存在：

```text
.superpowers/final-preview-20261214/gateway-curl-raw.log
```

| 层面 | 覆盖 | 结果 |
| --- | --- | --- |
| 四协议非流式网关合同 | OpenAI Chat、Codex Responses、Anthropic Messages、Gemini generateContent 两两组合 | 16/16，通过 curl 8.23.0 发送的非流式请求 |
| Responses WebSocket 与恢复 | 不可用切换、截断、取消后重连、原生重试、原生截断 | 5/5 |
| 实际 Codex CLI 传输 | Codex CLI `0.177.4` 经 PivotFlow 使用 HTTP 与 Responses WebSocket | 2/2；均为 1 次上游、HTTP 200、成功完成 |
| 固定版本 CLI 矩阵 | Codex `0.177.4`、Claude Code `2.1.346`、`codex-acp 2.13.0` | 原报告 13/13，复核可确认 10/13，18 条合成上游记录 |

协议与传输的 23 个网关场景和固定 CLI 矩阵分开记录。2026-12-15 [复核工具结果](../2026-12-15/L02-tool-result-verification.md)后，可确认工具回传 2/5，取消断连 3/3，进程树隔离 13/13，外部日志标记 0。

## 覆盖细节

`scripts/l02clis/gateway_contract_test.go` 的非流式合同测试对四种协议做 4×4 组合，核对路径、请求体中的模型和消息、`stream=false` 或 Gemini 无 stream 字段、响应文本、终态和 usage。最终 curl 回归保留了 curl 客户端身份，未把普通 Go HTTP 客户端结果冒充为 curl 结果。

同一测试中的五个 WebSocket 场景分别验证：服务不可用时切换备用渠道、截断流不伪造成成功、客户端取消后上游收到断连且不重放、原生连接失败后重试，以及原生截断后的错误终态。恢复场景检查新回合不会带回已取消回合的输入。

`scripts/l02clis/codex_transport_test.go` 使用固定的 Codex CLI `0.177.4`，通过配置分别关闭和开启 WebSocket 支持。两次实际 CLI 调用都记录为 `client_protocol=codex`，分别为 `transport=http` 与 `transport=websocket`，各只产生一次成功的 `/v1/responses` 上游请求。

固定版本矩阵的详细报告位于：

```text
docs/research/2026-12-14/l02-cli-matrix/run-20261214T-model-workspace/report.json
```

其中 ACP 子批固定 `codex-acp 2.13.0`、官方 SDK stable 入口和 Codex `0.177.4`。命令工具回传参数解析错误，合成上游误发 `PF_TOOL_DONE`。协议级取消得到 `stopReason=cancelled` 并观察到上游断连。该报告中的 `--api-key` 已脱敏。

## 全仓回归

新控制台嵌入后，最终全仓 Go 回归摘要位于 `.superpowers/final-preview-20261214/go-stable-summary.json`：

| 检查 | 结果 |
| --- | --- |
| `go test -p 2 -tags sonic ./... -count=1 -timeout=25m -json` | 7,078 通过、7 跳过、0 失败；43 个包通过、4 个无测试包跳过 |
| `go vet -p 2 -tags sonic ./...` | 通过 |
| L02 Linux amd64 测试包交叉编译 | 通过 |
| 文档与 diff 检查 | `pwsh -NoProfile -File scripts/validate_docs.ps1` 校验 218 份项目 Markdown，跳过 9 条本地 `.tmp-*` 链接。扫描范围排除 `.superpowers` 生成目录。`git diff --check` 通过 |

前一次 curl 诊断输出仍保留在 `.superpowers/final-preview-20261214/gateway-curl.log`，未被最终通过记录覆盖；最终完整 curl 重跑以 `gateway-curl-raw.log` 为准。

## 边界

- 上游全部为本机合成 loopback；不证明真实提供商接受性、真实认证、真实账单、生产数据库或部署行为。
- 固定 CLI 矩阵只覆盖本机固定版本；不外推到其它 CLI/版本、其它 ACP 客户端或其它 ACP 传输。
- 四协议合同中的 Gemini 是网关协议转换目标，不等于已验证 Gemini CLI；本机没有 Gemini CLI 证据。
- 网关 WebSocket 合同和 Codex Responses WebSocket 已验证，但不等于 TUI、app-server、Esc/Ctrl+C 用户界面语义或严格非流式 CLI 语义。
- ACP 工具场景使用合成沙箱中的固定无害命令，本轮没有实际触发权限请求；Node pipe 在当前 harness 中由测试侧 loopback Go broker 透明桥接，adapter/SDK 未修改。
- 只记录本地端点隔离和外部日志扫描，不宣称包级或进程级网络出口抓包证明；未执行发布、托管 runner、Docker、真实部署或长期观察。

因此，本轮关闭的是固定本地二进制的协议/传输回归缺口，不足以满足 L02 的完整验收，主账本继续保留 L02 未完成状态。
