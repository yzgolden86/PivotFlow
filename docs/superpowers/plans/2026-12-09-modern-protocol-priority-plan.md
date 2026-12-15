# Modern Protocol Priority Implementation Plan

> **For agentic workers:** 使用 executing-plans、systematic-debugging、test-driven-development、verification-before-completion 与 requesting-code-review。

**Goal:** 自动协商时，OpenAI Chat Completions 客户端优先使用上游 Responses；仅在上游明确不接受 Responses 时回退 OpenAI Chat Completions。

**Architecture:** 只改变 `auto` 对 `/v1/chat/completions` 请求族的候选顺序，Responses (`codex`) 在 OpenAI-compatible (`openai`) 前。既有候选可行性、URL声明、请求转换、能力缓存与失败分类继续生效；成功协议仍按已有的 channel/URL/client/request-family 键学习。HTTP/SSE错误仅在客户端响应尚未提交且证据表明协议不兼容时换协议；已提交/部分输出绝不重发。

**Tech Stack:** Go、既有协议转换注册表、httptest真实loopback上游。

**Spec:** 总纲L02（持续兼容）、全局可靠性/默认兼容约束、2026-12-09用户新增的Responses优先要求。插入修复不计入40项完成率。

## Global Constraints

- 不改客户端路径、模型别名、令牌协议准入或显式URL协议声明。
- 仅自动模式中 `/v1/chat/completions` 采用 Responses → OpenAI Chat → 其余可转换协议；其他请求族保留既有顺序。
- 识别用户给出的显式“此站点已禁用 Chat 接口，请使用 Responses”的上游拒绝，确保Responses先于该Chat请求发生；协议端点失败仍使用请求族范围的能力缓存。
- 不对流中途失败、任意断流、模型未知/停用、限流、鉴权错误进行协议重放；不重放已提交客户端响应。
- 自动协商关闭/显式OpenAI/明确协议URL仍维持其契约。

## Review Focus

- Responses原生成功与上游模型/请求体正确。
- Responses端点不存在/接口禁用后Chat回退；同URL/Key/模型；下一请求利用已学习协议。
- Responses只拒绝特定模型时，是否回退Chat需按任务特异拒绝语义；不能把未知模型变成协议能力结论或掩盖模型错误。
- SSE已发内容后断流不能尝试第二协议；响应头/未输出的错误事件只在明确协议不支持时允许安全回退。
- 多候选请求任务完整：过滤、令牌/URL声明、候选记录、冷却、日志、首字节和计费保持一致。

## Task 1：固定请求顺序和失败条件，实施候选顺序

**Files:** 修改 `internal/app/protocol_capability.go`、`internal/app/proxy_integration_test.go`；仅在RED证明需要时修改 `internal/util/classifier.go` 与 `classifier_test.go`、`proxy_forward.go`。更新本计划、总纲L02覆盖说明和此工作进度记录。

- [x] 新增真实loopback测试：auto + OpenAI Chat 客户端，Responses原生支持时只发Responses并正确转回Chat响应；先运行观察当前Chat优先而失败。
- [x] 新增测试：Responses返回明确端点禁用/404时，才退至Chat并成功；检查第二请求缓存使用Responses成功协议。
- [x] 新增拒绝分类夹具验证用户提供的中文禁用提示和既有endpoint 404/405；模型not-found/401/429不得被误判为不支持协议。
- [x] 流式返回完整Responses事件转换成功；提交部分输出后unexpected EOF不能发第二个协议请求。覆盖明确的未提交Responses SSE协议错误仅在证据充分时允许重试。
- [x] 保留Anthropic/Gemini原路径、Responses客户端、upstream/local模式、URL协议显式约束和请求模型/密钥准入回归。
- [x] 运行定向Go RED→GREEN、Go `./internal/... -count=1`、console全套验证、lint/vet，回归R01–R06读取/登录与已完成日志自动刷新矩阵；独立审查Critical/Important并关闭后更新完整证明。

本项只处理自动上游协议协商，不把控制台客户端默认接口选择器一并改为Responses；直接用户请求的路径及客户端选择保持显式。

## Final Verification · 2026-12-10

| Gate | Evidence |
| --- | --- |
| 原生非流式 Responses 成功学习 | RED：`TestProxy_AutoResponsesLearnsNativeNonStreamCompletion` 得到缓存 `("", false)`；GREEN：改为以 `ProtocolSuccess` 判断完整 JSON 终态后得到 `(codex, true)`。非流式 `incomplete` 仍不学习。 |
| 精确模型级拒绝 | HTTP 400/404/410/5xx 与 HTTP 200 未提交 SSE 均只回退 Chat，连续两次都重新探测 Responses，不污染 URL 能力缓存。 |
| 普通模型错误 | 普通 `model_not_found` 404 连续两次都只访问 Responses，不重放，也不写缓存。 |
| Go 定向回归 | `go test -tags sonic ./internal/app -count=1 -run 'Protocol\|AutoOpenAI\|AutoResponses\|ResponsesModel\|CodexOAuth\|SSE'` 通过，`ok github.com/yzgolden86/PivotFlow/internal/app 12.942s`。 |
| Go 全量 | `go test -tags sonic ./... -count=1 -timeout=20m` 通过；`internal/app 293.665s`、`internal/storage 174.679s`，所有包退出 0。 |
| 静态门禁 | `go vet -tags sonic ./...`、`npm run typecheck`、`npm run build`、`git diff --check`均退出0。 |
| console | `npm test -- --run`：633/633，0 failed。 |
| 最终二进制 smoke | `.tmp-protocol-e2e/pivotflow.exe` SHA-256 `615ef680657db4131ad9f8c2dbdcdb3f7a31bc877a42d098a4b2482e50356cc9`；真实loopback 27组通过，证据 `.tmp-protocol-e2e/run-1796850890172/evidence.json`。覆盖并发、取消、迟到失败、已提交输出、普通错误、协议禁用、精确中英文拒绝及缓存隔离。 |
| 独立审查 | 两轮Critical/Important缺口均以RED→GREEN关闭；最终复审 Critical 0 / Important 0 / Minor 0，明确放行。 |
| UI/日志回归 | 最终二进制真实旧库 Playwright通过；证据 `.superpowers/sdd/2026-12-09-log-auto-refresh-plan/real-db-e2e/run-1796851091553/evidence.json`。R01–R06既有浏览器证据与当前633项console、全量Go门禁保持一致；本次协议改动为后端选路，不改变页面契约。 |

**Ruling:** “Responses优先、明确不支持才回退Chat”的实现与本次发现的回归修复已完成本地验收。这不等同于L02整体完成：固定上游版本矩阵、真实站点差异观察、真实部署和长期运行仍待单独证据。
