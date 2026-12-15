# L02 固定快照、原始差异与合同索引

日期：2026-12-11。关联：[既有审计起点](L02-existing-protocol-contract-audit.md)、[reset本批](L02-reset-contracts-verification.md)、[主账本](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。本记录补充固定来源核对，不是同步新版本或CLI实测认证。

## 固定来源与取证

实际HTTP200获取 `caidaoli/CLIProxyAPI` 提交`2b9a9d23d2226efdea25d9710f217208cb52ff8b`的提交对象、完整recursive tree和codeload tar.gz。提交记录时间`2026-08-04T23:58:33Z`，tree为`e0511108bb3dcf21b2f1186508c603c1d32174cf`，tree的`truncated=false`。继续沿用本地UPSTREAM的`fork/v8.61.0`快照，不将日期或tag当最新版本结论。

| 保留证据（仓库上级） | SHA256 |
| --- | --- |
| `.tmp-l02-cliproxy-snapshot.tar.gz`，4,822,562 bytes | `ef68dc3a84d581cefc4b162a0bf2294470d2be825d36cd862b1d61186995ad08` |
| `.tmp-l02-cliproxy-commit.json` | `0f86f7473b221ea6220aee7b6eef0e13bfd57225d208c4d3d3d7db6ed11afa69` |
| `.tmp-l02-cliproxy-tree.json` | `712b18449ee8ec622b123d8d91d9f42f9588ab220d775e8eb7f5250dbcc8d720` |

本地103个Go文件逐个枚举。四协议及common映射到`internal/translator/`，thinking/signature/util/misc按原目录映射；`misc/mime_type.go`显式映射原`misc/mime-type.go`，不是本地独有文件。99个具有对应上游文件的条目，均从归档读取原始字节，按`SHA1("blob " + byte_length + NUL + bytes)`与固定tree逐项匹配，无不一致。

只为差异可读性进行CRLF→LF和六个明确模块import前缀替换；这不是语义等价证明。分类结果：

| 类别 | 仅import/换行相同 | 仍有本地差异 | 无对应同路径文件 | 合计 |
| --- | --- | --- | --- | --- |
| 生产Go | 14 | 41 | 4 | 59 |
| 测试Go | 24 | 20 | 0 | 44 |
| 合计 | 38 | 61 | 4 | 103 |

机器明细保留在本计划工作区`upstream-source-audit.json`，包含每个本地SHA256、原文件SHA256、原Git blob、分类与差异行数；完整归一化diff为`upstream-source-diff.patch`。工作区为`.superpowers/sdd/2026-12-11-l02-reset-contracts-plan/`，因未提交保留证据，不清理。

- manifest SHA256：`899c501d42b1736574903fb3e87d26c45f1be28b256c071517e92fa510b57f65`。
- diff SHA256：`8b116741fff6e5ab9803992121ab61265299120248faaa6d85fd6e6790a2a94e`。
- 本地独有四个生产文件：`common/anthropic_response.go`、`common/gemini.go`、`registry/models.go`、`util/function_name.go`。它们是本地合同/静态封装，不能标成原样上游复制。
- 保留MIT许可证；本地LICENSE与固定来源只存在末尾空白/换行差异，去除末尾空白后全文相同，原Git blob`e3305a12a6147f3eb16d4bf0057e89819892d626`。没有修改许可证。
- `registry/models/models.json`本地SHA256为`fe9a598ab1ce4c76bf96b6cbccf5f4988fe2711116f4cf4ce717617d8da1f9d0`；本次未在归档找到字节完全相同的JSON，保留为下一批数据来源核对项，不据此认定模型能力或价格正确。

后续[模型目录来源核对](L02-model-catalog-source-audit.md)已找到固定上游`internal/registry/models/models.json`，匹配原Git blob，确认12组仅两条删除、其余字段/顺序相同；该后续不改本段历史清单摘要。[重放合同](L02-replay-corpus-verification.md)补充stream/summary控制，并修复Claude→Responses无条件stream=true；本地实现身份以该后续的最终清单为准，不能继续把上表历史SHA当作修复后当前字节。

后续（2026-12-12）：[Anthropic非流式SSE终态](../2026-12-12/L02-anthropic-terminal-verification.md)继续审计本地独有`common/anthropic_response.go`，真实Registry与代理复现截断被伪造成功后收紧消息生命周期。本批完成时的当前清单以该后续记录为准；原始快照与上一批清单保留为历史证据，不改写旧摘要。

后续（2026-12-12）：[共享差异语义审计](../2026-12-12/L02-source-delta-audit.md)重新核对99原blob，重建修复前103文件/307hunk，完成19个support文件/52hunk归类，另46转换器文件/255hunk明确待验。该审计发现Gemini schema名字映射分类回退及三项被删回归，[同根TDD修复](../2026-12-12/L02-schema-name-map-verification.md)恢复固定上游分类，并补三入站/两种stream与required保留断言。旧diff/清单只表示修复前身份，修复后源码及门禁以新记录为准，不把待验转换器写成已独立认证。

## 已记载本地修补的精确合同入口

表内源码路径相对`internal/protocol/cliproxy/`；测试为本地Registry/核心合同，合成输入不等于外部客户端运行。请求和响应转换方向以函数及Registry注册为准，不能只按目录名猜方向。固定原Git blob与本地SHA均在上述机器明细中可查。

| 原始差异/本地合同 | 源文件、固定Git blob | 精确回归入口 |
| --- | --- | --- |
| Responses→Chat缓存写usage与不可泄露encrypted carrier | `codex/openai/chat-completions/codex_openai_response.go`，`ad9dace1e7057cf77901ba3144c416f9d26a4518` | `TestConvertCodexResponseToOpenAI_StreamForwardsCacheWriteTokens`、`TestConvertCodexResponseToOpenAI_NonStreamForwardsCacheWriteTokens`、`TestRegistry_TranslateResponseNonStream_CodexToOpenAI_ReasoningAndUsageDetails` |
| Chat→Responses终态、工具call完成与分片 | `openai/openai/responses/openai_openai-responses_response.go`，`eae6e4fcbab84e15185403c243ee4feca4eeb5eb` | `TestConvertOpenAIChatCompletionsResponseToOpenAIResponses_ResponseCompletedWaitsForDone`、`TestRegistry_Stream_OpenAIToCodex_ToolCalls`、`TestRegistry_Stream_OpenAIToAnthropic_ToolCalls_AllSplitPoints`（相邻合同） |
| Claude system/instructions与rich tool result | `codex/claude/codex_claude_request.go`，`6b5bfb0bc1d7385348b1bff7e6b135393ce6b467` | `TestConvertClaudeRequestToCodex_SystemMessageScenarios`、`TestRegistry_TranslateRequest_SystemOnlySemantics_OtherSources`、`TestRegistryRequestSemantics` |
| Claude→Responses保留stream参数，OAuth传输单列 | 同一`codex/claude/codex_claude_request.go`及原Git blob | `TestL02ReplayRequestDirections/anthropic_to_codex/stream_false`、`TestL02ReplayAnthropicNonStreamUsesNativeResponsesJSON` |
| Gemini→Responses stream/summary，逆向不泄露控制 | `codex/gemini/codex_gemini_request.go`与`gemini/openai/responses/gemini_openai-responses_request.go` | `TestL02ReplayGeminiResponsesControls`、十二方向请求与JSON/SSE重放 |
| Anthropic非流式SSE不得把截断伪造成成功JSON | 本地独有`common/anthropic_response.go`，无对应上游blob | `TestL02AnthropicNonStreamRequiresTerminalSSE`、`TestL02AnthropicSSEPreservesNonemptyStopReasons`、`TestL02AnthropicTruncatedSSEProxyDoesNotReturnSuccess` |
| Claude→Gemini adaptive effort、level钳制 | `gemini/claude/gemini_claude_request.go`，`8a2259b7a3a68a2d3a04bb17eeac10dea3737a09` | `TestRegistry_TranslateRequest_AnthropicToGemini3_UsesThinkingLevel`（含absent effort、声明level及suffix用例） |
| Claude JSON/SSE reasoning、redacted carrier及cache usage | `claude/openai/responses/claude_openai-responses_response.go`，`5657b0da32eacdbd7d39557ee0355fa94b741d92` | `TestConvertClaudeResponseToOpenAIResponsesNonStream_RedactedThinkingBecomesMarkedReasoningItem`、`TestConvertClaudeResponseToOpenAIResponsesNonStream_ReportsCacheTokens`、`TestRegistry_TranslateResponseStream_AnthropicReasoningAndUsageDetails` |
| Gemini签名顺序、函数与trailing signature不丢失 | `gemini/openai/responses/gemini_openai-responses_response.go`，`264fdb5726ff6df64f30ec96553dfac7f3b2e94c` | `TestConvertGeminiResponseToOpenAIResponses_FunctionAndTrailingSignaturesRoundTrip`、`TestConvertGeminiResponseToOpenAIResponses_SignedTextAndTrailingSignatureRoundTripInOrder`及同文件non-stream对照 |
| signature ownership/并行函数，不引入runtime logger | `signature/gemini_sanitize.go`，`959800bc1eb76f04fb91a2fd71fbb82648b3394e` | `signature/gemini_sanitize_test.go`、`TestConvertOpenAIResponsesRequestToGemini_NativeParallelCallsPreserveUnsignedSibling` |

表中只把已核对的差异类别映射到确实存在的测试，不声称41个生产文件的每一行差异均已完成语义审查，也不将“测试通过”当差异必要性的证明。下一批需补Codex/Gemini stream+summary的专门断言、嵌入模型JSON来源、其余差异逐项取舍；本批没有改任何CLIProxy产品文件。

## 固定矩阵的证据分层

本地转换版本身份为固定上游commit加机器清单中的当前本地摘要；Registry有12方向的request/non-stream/stream注册、同协议透传。此次全仓回归实际执行这些本地合同，但外部CLI版本栏仍为未认证：

| 输入族 | 本地固定协议合同 | 外部CLI固定版本/实测 |
| --- | --- | --- |
| Chat Completions | Registry和核心合成回放 | 未取得固定CLI运行记录 |
| Responses HTTP/SSE/WS | Registry、代理取消/终态、WS重连合同 | 未取得固定Codex CLI运行记录 |
| Anthropic Messages/SSE | Registry工具/思考/usage合同 | 未取得固定Claude Code运行记录 |
| Gemini generateContent/SSE | Registry工具/签名/level合同 | 未取得固定Gemini CLI运行记录 |

不把模型营销名、注册存在或本地工具已安装等同于实际兼容。接下来沿此索引补固定版本请求/错误原文；真实上游版本、部署与长期观察继续独立记录。L02整体仍未完成。
