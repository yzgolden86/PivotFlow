# L02 跨协议 Gemini 流式转发与 G02 本机构建验证

2026-12-15，Asia/Shanghai。基于工作树 `feat/personal-experience-20261207`，基准提交 `42347b3e273311271c5a80792831531ad2866ab1`，包含未提交改动。关联[总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)、[上一轮传输验收](../2026-12-14/L02-protocol-transport-verification.md)和[本机浏览器复验](../2026-12-14/LOCAL-PREVIEW-verification.md)。

## 从三项失败定位到请求构建

四协议的流式语料送入编译后的网关时，Chat、Responses 和 Anthropic Messages 转向 Gemini 的三项用例失败。合成上游实际收到 `:streamGenerateContent`，缺少 `?alt=sse`。原生 Gemini 请求携带此参数，测试通过。随后直接测试 `TestBuildProxyRequest_GeminiStreamQuery`，同三个方向失败。

`internal/app/proxy_forward.go` 中跨协议转发会丢弃客户端查询参数。修复后，由网关在跨协议转向 Gemini、流式且地址没有精确 URL 标记时生成 `alt=sse`。保留原有查询隔离，非流式和精确地址不追加该参数。请求构建六个用例均通过。

`internal/testutil/l02replay` 供协议层与编译后网关共用。原校验会接受错误帧后伪成功的流。新反例先在旧断言下复现，再核对事件类型、错误、文本、用量、终态顺序和结束标记。Chat 允许结束原因后的独立用量帧。此处只校验固定的合成文本语料。

本机 `.superpowers/final-preview-20261214/` 下的 `l02-sse-gateway-red.log`、`l02-sse-app-red.log`、`l02-sse-app-green.log`、`l02-sse-red.log`、`l02-sse-checker.log` 和 `l02-sse-gateway-build.log` 保留编译后失败、请求构建、校验器和重建验证证据。

## 同一网关程序的回归

本轮使用 Windows `amd64` 程序 `d069dd10…`。网关结果保存在 `.superpowers/g02-gemini-sse-20261215/gateway-curl-codex.log`。客户端和合成上游均使用回环地址。

| 范围 | 实测 |
| --- | --- |
| curl 8.23.0 非流式 | Chat、Responses、Messages、Gemini 两两组合，16/16 |
| 流式 HTTP | 同四协议 16/16，核对请求方法、路径、查询、请求体、SSE 类型、文本、终态、用量和上游次数 |
| WebSocket | 不可用切换、截断、取消重连、原生重试及原生截断，5/5 |
| Codex CLI 0.177.4 | HTTP 与 Responses WebSocket，2/2 |
| 编译后网关合计 | 39/39 |
| 独立固定 CLI 矩阵（本地记录 `l02-cli-matrix/run-gemini-sse/report.json`） | [工具结果复核](L02-tool-result-verification.md)后可确认 10/13，其中工具回传 2/5。18 条上游记录、3/3 取消断连、13/13 进程树隔离，外部日志标记 0 |

对应的 `go test -p 2 -tags sonic ./... -count=1 -timeout=25m -json` 记录 7,106 个测试节点通过、7 跳过、0 失败，43 个包通过、5 个无测试包。`go vet -p 2 -tags sonic ./...` 通过。记录见 `.superpowers/final-preview-20261214/go-l02-gemini-sse-summary.json` 和 `vet-l02-gemini-sse.log`。

## G02 本机产物

`.superpowers/g02-gemini-sse-20261215/` 保存 `summary.json`、`binary-web-presence.json`、`windows-attestation.json` 和 `verified-final.json`。281 个控制台输入、81 个网页文件、ZIP 内的资源和五个程序内的资源已核对。Windows 原生执行自检及 `attest`。另外四个目标仅在本机交叉编译并核对嵌入内容。

| 对象 | SHA-256 |
| --- | --- |
| `stage/web/release-assets.json` 文件 | `3607ccf87b5dd046a40fee0d81f6bdc3b6b0d51909abb594166d3d645dd9a1f1` |
| `releaseassets.Digest` 重新序列化的清单 | `30c911f23302c24bc22ff15780ea9e72b30665473d8841b0e7ec490987b01cc7` |
| `release-web.zip` | `28b873d73340c7204ec979e64bc26d17ae0a6a480f6f657b018d0538a670ea7a` |
| Windows amd64 | `d069dd108d3f702ae4d5a5284380e5e53deb03b1177fa6f67042a7d71d9ab4ca` |
| Linux amd64 | `100741aa24c07eb855f5e767ecb435c481a348178ddc7c5e22fa61f310ed9406` |
| Linux arm64 | `c93915becec8ffe561ea506ba22036ed08129b6041c1df63e3400a9ab9b48604` |
| macOS amd64 | `4593cbeeec0ec04afb5270db421cbf53a8bc6177cb52bcc3c0cb07cec27ada06` |
| macOS arm64 | `551ec63f3d449d4616806aae28f6d9ea9755e4d4d576943c78b4b8ddc1357dad` |

## 验收边界

四协议网关运行的是合成上游。仍缺 Gemini CLI、更多版本和客户端、真实提供商接受性及部署观察。外部日志标记只反映日志扫描。Docker 服务处于停止状态，未执行镜像运行、托管平台间的资源交接、发布或部署。[O08 长测](O08-restart-verification.md)单独记录。
