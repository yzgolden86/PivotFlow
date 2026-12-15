# L02 工具回传纠错与 Gemini 图像验证

> 后续复验：本页的 19/22 为中间结果。修复 Codex Windows 隔离沙箱、工具输出解析与 Gemini 参数匹配后，最终固定 CLI 矩阵达到 22/22，详见[沙箱与命令场景复验](L02-cli-matrix-sandbox-fix-verification.md)。

2026-12-15，Asia/Shanghai。[总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)仍为 37/40。完整 CLI 报告（本地记录 `l02-cli-matrix/run-gemini-tools/report.json`）记录 **19/22 通过，3 项失败**。本轮修复了网关丢失工具图片和测试把错误结果计为成功的两个问题。测试只访问本机合成上游。

## 历史结果更正

旧运行（本地记录 `l02-cli-matrix/run-gemini-sse/report.json`）报告 13/13。复查当时的请求记录（本地记录 `l02-cli-matrix/run-gemini-sse/upstream/requests.jsonl`），Codex 原生、Codex 转 Anthropic 和 ACP 三个工具回合都在解析参数时报缺少 `cmd`。合成工具端生成了 `command`，与客户端声明不符。旧检查在第二轮整个请求体查找 `PF_TOOL_OK`，匹配了第一轮参数里的命令文本，随后合成上游返回 `PF_TOOL_DONE`。三项均缺少有效工具输出。该次可确认 **10/13**，其中工具 **2/5**，两项均来自 Claude Code。

对 12 月 13 日至 15 日已有的 18 个 `run-*/upstream/requests.jsonl` 逐轮复核。在 Responses 中取 `input` 的 `function_call_output.output`，在 Messages 中取用户的 `tool_result.content`，再按模型与同目录 `report.json` 交叉比对。11 次运行中 24 条 `tool_output_returned=true` 对应缺少 `cmd` 的解析错误。其中 23 项用例曾计入通过，1 项同时因权限断言失败。原始报告未改写。本机逐轮统计在 `.superpowers/g02-gemini-tools-20261215/historical-cli-audit.json`。

| 历史目录 | 每次误报的工具输出数 |
| --- | ---: |
| 12 月 13 日 `021100Z`、`021441Z`、`021831Z`、`025854Z`、`034411Z` | 2 |
| 12 月 13 日 `035824Z`、`035938Z` | 1 |
| 12 月 13 日 `035956Z`、12 月 14 日 `current-binary`、`model-workspace`、12 月 15 日 `run-gemini-sse` | 3 |

## 测试修正

`scripts/l02clis/` 现在按声明生成工具参数，检查实际结果所在字段、调用标识、错误状态、回合顺序和精确请求次数。无效工具结果会使合成上游返回 HTTP 400。七个反例覆盖参数回显、错误调用 ID、非零退出、工具声明中的伪结果、重复回传、错误标记和错误工具 ID。修复前七项均被接受，修复后均被拒绝。选择用例时混入未知名称也会报错。

本机命令用例用 `exec_command` 读取测试目录中固定的 `pf-tool-output.txt`。命令审批拒绝时按失败记录。另增独立 `view_image` 用例，仅读取该用例目录下生成的 8×8 PNG，解码回传数据并比对全部 64 个像素。缺读图工具时直接失败。图像和命令用例分开统计。

## 网关修复与实测

Codex 回传 `function_call_output.output` 数组。`gemini_openai-responses_request.go` 原先只读取字符串。使用同一份新 CLI 测试对照两个编译后的网关。

| 网关 | 第二回合的 Gemini 合成上游所见 |
| --- | --- |
| `d069dd10…` | `functionResponse.response` 为 `{}`，丢失 PNG，严格上游拒绝，HTTP 400 |
| `69fe6454…` | 调用和结果 ID 一致，`view_image` 的结果后紧跟 `inline_data`，图像逐像素一致，HTTP 200 |

修复沿用仓库中 Claude 工具图像的布局。编码在数据 URL 中的图片独立传递，其余数组块在 `response.result` 中保留顺序和类型。纯文本及 JSON 字符串沿用原逻辑。`TestResponsesGeminiToolOutputParts` 和 `TestResponsesGeminiToolImagesRemainWithOrderedCalls` 覆盖流式与非流式、图文混合、空数组、远程引用、乱序并行结果和多图。修改属于[本地转换补丁](../../../internal/protocol/cliproxy/UPSTREAM.md)，未更新同步提交。

## 固定 CLI 全量结果

实际客户端为 Codex `0.177.4`、Claude Code `2.1.346` 和 codex-acp `2.13.0`。22 个用例定义（本地记录 `l02-cli-matrix/run-gemini-tools/manifest.json`）与34 条上游记录（本地记录 `l02-cli-matrix/run-gemini-tools/upstream/requests.jsonl`）可按模型和请求 ID 核对。通过的 19 项共 26 条上游记录。22 项均记录进程树隔离，外部端点日志标记 0。此检查未覆盖包级网络流量。

| 场景 | 结果 | 证据 |
| --- | --- | --- |
| 文本 | 7/7 | 原生、跨协议和 ACP 均返回 `PF_OK` |
| Codex 读图 | 4/4 | 原生 Responses、ACP、转 Anthropic、转 Gemini 均回传正确 PNG |
| Claude Code 工具 | 3/3 | 原生 Messages、转 Responses、转 Gemini 均回传 `PF_TOOL_OK` |
| 取消 | 5/5 | 4 项进程级断连，1 项 ACP `session/cancel`，上游均观察到断连 |
| Codex 命令 | 0/3 | `codex-native-responses-tool`、`codex-cross-anthropic-tool` 和 `codex-acp-gateway-tool` 均无有效命令输出 |

Gemini 六项包含两客户端各自的文本、工具、取消。对应八次上游请求均带 `alt=sse`，核对了请求路径、无 `stream` 字段、工具配对及断连。这里使用 Gemini 协议合成服务。Gemini CLI 和真实提供商接受性仍待验。

三项命令用例中，两个直接运行的 Codex 客户端返回 `approval request failed`。ACP 子进程的 `Get-Content -LiteralPath pf-tool-output.txt` 被策略拒绝，自动审批复核未完成。该用例观察到 4 条请求，超过预期 2 条。ACP 客户端收到的权限请求数为 0。合成上游对四条无效结果均返回 400。整个矩阵返回退出码 1，未放宽权限或将读图用例计作命令通过。

在已安装这些固定客户端的本机上，指定新输出目录复测完整矩阵。

```powershell
pwsh -NoProfile -File scripts/l02-cli-matrix.ps1 -ServiceBinary .superpowers/g02-gemini-tools-20261215/dist/pivotflow-windows-amd64.exe -Output .superpowers/l02-tools-recheck -CaseTimeout 60s
```

## 同一构建的验收

工作树基于 `42347b3e273311271c5a80792831531ad2866ab1`，包含未提交改动。本轮证据根目录为 `.superpowers/g02-gemini-tools-20261215/`。修复前测试日志 `cli-tool-red.log`、`cli-image-gemini-red.log`、`cli-gemini-red.log` 等保存在 `.superpowers/g02-gemini-sse-20261215/`。编译后对照运行见 `run-old-gemini-tool/` 和 `run-gemini-six/`。

| 检查 | 实测 | 本机记录 |
| --- | --- | --- |
| 全仓 Go | 7,143 通过、7 跳过、0 失败，43 个包通过、5 个无测试包。`go vet -p 2 -tags sonic ./...` 通过 | `go-all.jsonl`、`go-all-summary.json` |
| 编译后网关 | 39/39，curl 非流式 16 项、HTTP 流式 16 项、WebSocket 5 项、Codex 双传输 2 项 | `gateway-curl-codex.log` |
| Chromium | 30/30，桌面和手机各 15 项。今日 16 条、本月 48 条。无浏览器错误、HTTP 失败、外部请求和探测提交 | `browser-20261214T175128Z/verification.json` |
| G02 | 281 个前端输入、81 个网页文件、ZIP 与五个程序的嵌入内容均已核对，Windows 原生自检和证明通过 | `summary.json`、`verified-final.json`、`windows-attestation.json` |

| 对象 | SHA-256 |
| --- | --- |
| Windows amd64 | `69fe64546aaf9c18ee67b7b0f60a97e533b3190df985f4567c569b342ce6ffaf` |
| Linux amd64 | `e3cf7ef9c451d1014480c5ce9e7932b301dd4cf31cd58b84ad06f89519ca3929` |
| Linux arm64 | `08a0fd82c213dffcf35e618e14612843051c2a9ecacae13392b377b8811c37a0` |
| macOS amd64 | `4ec81354d5a04b84521e8375df5ba916a6f324b2d389a6957a47959e268c65a7` |
| macOS arm64 | `29c35a47383daf96b66196ef1230274008005e2acee6ab25e2b925567270aa2f` |
| `release-web.zip` | `2bdd6b20ff75d1ccd791389c114b52ec709d78605c8628598c6314087eb9e2df` |
| CLI 报告 | `ee8b40e56aeec369175e8bbc7dd594e98103085c176ff075c5b7ee90af8e36ec` |

四个非 Windows 目标为交叉编译。托管构建和镜像仍未执行。浏览器验收用独立演示库和回环端口 `18088`，验收后关闭了该临时进程。[常驻预览](../2026-12-14/LOCAL-PREVIEW-verification.md)和 [O08 长测](O08-restart-verification.md)保持原有进程，运行 `d069dd10…`。长测结论只适用于其记录的构建。
