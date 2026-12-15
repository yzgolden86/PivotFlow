# L02 四协议重放语料验证

开始：2026-12-11；最终门禁跨日至2026-12-12，时区Asia/Shanghai，保留原计划和目录身份。关联：[子计划](../../superpowers/plans/2026-12-11-l02-replay-corpus-plan.md)、[设计](../../superpowers/specs/2026-12-11-l02-replay-corpus-design.md)、[主账本](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。本记录随本批最终门禁补充，未完成步骤不计通过。

语料为`internal/protocol/testdata/l02-replay-v1.json`，合同身份`pivotflow_four_protocol_replay_v1`。全部记录为手工合成，固定来源commit为`2b9a9d23d2226efdea25d9710f217208cb52ff8b`；不是CLI流量或实际部署认证。

## 请求合同与真实修复

`TestL02ReplayRequestDirections`重放十二方向×stream=false/true，检查系统、用户、工具声明/调用/结果名、call ID配对、结构化参数、required/schema及stream。Gemini JSON不要求携带URL层model或Responses stream控制；Gemini缺省工具ID时仍校验工具名与成对关系。

首跑观察器把合法字符串/数组、Gemini URL模型和两种schema字段视作错误，已先纠正测试，不能计作产品修复。纠正后Registry的`anthropic_to_codex/stream_false`确实失败，代理普通API Key Responses上游也因被改为stream=true返回400。代理测试首次因共享测试transport未注册原生httptest主机而502，改用仓库handler注册工具后才取真实RED。

最小修复：`ConvertClaudeRequestToCodex`接收stream参数并传入输出，替代无条件true。普通非流式请求现在保留原生Responses JSON；OAuth层原有流式收集器通过既有回归。新增代理测试同时检查客户端Anthropic JSON、end_turn、3/5 usage和仅一次上游请求。

证据保留在仓库上级：`.tmp-l02-replay-request-red-confirmed.jsonl`、`.tmp-l02-replay-proxy-red-confirmed.jsonl`、`.tmp-l02-replay-task1-green.jsonl`。Task1最终命令为`go test -tags sonic ./internal/protocol ./internal/app -run '^TestL02Replay' -count=1 -json`，退出0，完整日志保留在本计划SDD工作区`task-1-tests.log`。

## Gemini与Responses控制

Gemini→Responses保持调用参数stream，显式`reasoning.summary=auto`与encrypted include；逆向Responses→Gemini不注入这三种Responses控制字段。summary本来正确，记录为行为刻画；受控auto→detailed错误变异令两种stream测试均RED，随后恢复原字节，SHA256为`542642ae7ccdf3c78960492c1acd864d8f01548fbefdc8984ebb0726c1a0880e`。变异日志为`.tmp-l02-replay-summary-mutation-red.jsonl`，正式源码无残留。

## JSON与SSE重放

`TestL02ReplayJSONResponseDirections`与`TestL02ReplaySSEResponseDirections`各覆盖十二有向转换。响应的from为上游、to为客户端，原始request取客户端协议，再反向翻译为上游request；每方向单独保存SSE state。两组首跑全部通过，记录为既有行为刻画，未改响应转换产品逻辑。

| 上游响应 | 客户端目标（各自独立JSON/SSE） |
| --- | --- |
| Chat Completions | Responses、Anthropic、Gemini |
| Responses | Chat Completions、Anthropic、Gemini |
| Anthropic | Chat Completions、Responses、Gemini |
| Gemini | Chat Completions、Responses、Anthropic |

均断言完整可见文字`contract-answer`、输入3/输出5 token及目标协议终态。SSE还要求恰好一次完成事件、OpenAI DONE或Anthropic end_turn/message_stop，拒绝DONE后的实质事件。工具请求除固定ID/参数外，检查单一有序回合和目标role，不能用重复相同项覆盖观察结果。

## 一次独立审查与修复

Erdos只读审查确认stream修补、转换方向、OAuth边界和目录全部字段/顺序；无Critical，三项Important在一个修复轮次关闭：

- 早到的DONE曾仍能通过最终累计断言；新增`TestL02ReplayRejectsSSEAfterDone`先RED，加入终态状态后GREEN。合法finish/usage尾帧仍允许在DONE之前。
- 标量工具观察会漏掉乱序/重复；新增`TestL02ReplayRejectsMalformedToolTurns`先RED，四种协议逐项拒绝结果先于调用、重复调用/结果，以及携带role的协议中的错误角色，再GREEN。
- Responses→Gemini的原输入未携带reasoning/include；加入非空reasoning/summary/include和true源stream后，临时让converter复制字段令false/true两分支RED。恢复源码SHA256`45ceceb3961193f219266c8cfbbe8abd8f9e6dfaf48caaf2592ab501d9c3771e`后GREEN，无产品变异残留。

修复证据为仓库上级`.tmp-l02-replay-review-guards-red.jsonl`、`.tmp-l02-replay-review-guards-green.jsonl`及`.tmp-l02-replay-reverse-controls-mutation-red.jsonl`；审查包与逐项裁定保留在本计划SDD工作区。未派发第二轮审查。

延后Minor一项：[模型来源机器清单](L02-model-catalog-source-audit.md)的`upstream_tree`误标API响应commit SHA，真实tree及原始blob/字段比较有效性已单独说明。既有午夜测试与下列审计阻塞另记，不混作本批新产品缺陷。

## 最终门禁与已知限制

首轮全仓日志保留为`.tmp-l02-replay-full-midnight-red.jsonl`。2026-12-12 00:02:02，旧`TestHandleChannelModelStatsReturnsTodayStatsForRequestedChannel`用now-3min生成上一天数据，却仍期待三条当天统计，实际1成功/1失败；本批未修改该测试或统计逻辑。00:04:53同源码窄重跑通过，保留`.tmp-l02-replay-midnight-rerun.jsonl`，随后在审查修复后重新全仓运行。

审查修复后的最终`go test -tags sonic ./... -count=1 -json`于2026-12-12 00:16:48终态退出0：**6,546通过、6跳过、0失败**；40包通过、5包无测试。日志为`.tmp-l02-replay-final.jsonl`。本批新增78个通过节点，8个新增顶层测试分别调用`validate_report`确认在正确包执行且全部完成，没有跳过或未结束测试。

实际`go vet -tags sonic ./...`与`go build -tags sonic -o ../.tmp-l02-replay-final.exe .`退出0，构建SHA256为`4203912cc3ac2b9bc7fa06d5822ceac1ae0f4eb24cadb499dc51157deb33ca96`。产品字节在受控变异后已恢复；最终测试补强只改测试文件。

确定性脚本`bash .agents/skills/sync-cliproxy-core/scripts/verify.sh --tests`退出1，日志`.tmp-l02-replay-snapshot-audit.log`：Windows工作副本`.claude/skills/sync-cliproxy-core`为普通文件而git索引为120000符号链接；既有`internal/storage/migrate.go:1006`尾空行使全仓diff-check失败。脚本在测试前退出，不能写作审计通过；未改工作区链接或无关迁移，实际Go回归独立执行。

本批文件的定向diff-check与gofmt检查通过。7份相关文档的本地链接及主线勾选通过校验，T01/T02暂缓项不计入40项。机器验证产物为SDD工作区`final-verification.json`；本批103个快照Go文件、语料/测试、UPSTREAM/LICENSE和依赖摘要为`final-source-manifest.json`，SHA256`b24d061acfec1ddb7f6837a04c502d0f73888bf6f11c75905f6c3ed4fed1ea07`，固定上游commit加该本地清单构成本批实现身份。HEAD仍为`42347b3e273311271c5a80792831531ad2866ab1`，工作区未提交，证据目录保留。

本批静态目录来源已核对，详见[模型目录报告](L02-model-catalog-source-audit.md)。外部CLI固定版本、真实账号/站点、部署/数据库与剩余原始差异语义继续独立记录。L02整体未完成，主线仍31/40。
