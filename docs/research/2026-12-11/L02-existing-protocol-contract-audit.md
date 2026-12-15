# L02 既有协议合同与固定快照审计起点

日期：2026-12-11。关联：[主计划L02](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)、[Responses优先已完成子行为](../../superpowers/plans/2026-12-09-modern-protocol-priority-plan.md)。本记录为下一批只读准备，不改变协议产品代码，不增加完成项。

后续推进（同日）：已完成[reset契约与验证](L02-reset-contracts-verification.md)，并实际取得固定远端归档/tree，形成[原始差异与合同索引](L02-fixed-snapshot-source-audit.md)：99个原Git blob匹配、103个Go文件分类，新增83个Go通过节点。下文保留当时的审计起点，不将历史“未获取远端”误读为当前结果。L02整体仍缺实际CLI固定版本矩阵等证据，主线保持31/40。

后续推进（2026-12-11至12-12）：[四协议合成重放](L02-replay-corpus-verification.md)补齐十二请求方向×两种stream及十二JSON/十二SSE语料，修复Claude→Responses忽略stream参数，并补summary/控制泄露、终态与工具顺序观察合同；[静态模型来源](L02-model-catalog-source-audit.md)已确认固定原Git blob及两条删除。首跑/修复/独立审查/最终门禁以这两份后续记录为准，仍不能把合成语料当真实CLI认证。

后续推进（2026-12-12）：[Anthropic非流式聚合终态](../2026-12-12/L02-anthropic-terminal-verification.md)追踪本地独有共享normalizer，修复缺message_stop的文字前缀错误生成成功JSON；继续保留外部CLI未认证及其它差异未全审的边界。

后续推进（2026-12-12）：[共享差异索引](../2026-12-12/L02-source-delta-audit.md)完成19文件/52hunk语义归类，完整来源再次核对99blob，46转换器文件/255hunk仍待验；发现的schema名字映射回退已进入[同根TDD验证](../2026-12-12/L02-schema-name-map-verification.md)。修复前和修复后证据身份分开，真实CLI矩阵仍未认证。

## 证据身份

本地`internal/protocol/cliproxy/UPSTREAM.md`记录来源为caidaoli/CLIProxyAPI、模块路径router-for-me/CLIProxyAPI/v7、提交`2b9a9d23d2226efdea25d9710f217208cb52ff8b`、标签`fork/v8.61.0`及同步日期2026-08-05。这里核对的是仓库已记载的固定身份与本地文件，没有重新获取远端源码验证每个blob，不能称为“已完成远端逐文件diff”或当前最新版本。

| 本地输入 | SHA256 |
| --- | --- |
| `internal/protocol/cliproxy/UPSTREAM.md` | `e35560c4cd2c862d201775aa19df645ad84d5382f622696cd84dfcb041ac7906` |
| `internal/protocol/builtin/register.go` | `0d9bc50d1de1d699578960a7b5ecd6345aa5636bf3b8d05b8940695f7038556f` |
| `internal/protocol/registry.go` | `b3ef1269ca31cc3ee5ca75b925fbefa9ebdde093646280a6ed3da840cdf6acf2` |
| `internal/app/protocol_capability.go` | `fd4d9fa6fee8bf15411df453377fe583867c68061c5166032cdec937e7244a7b` |
| `internal/util/classifier.go` | `31d046ec17a6e20dd0119126c15efe17cfa9868e389ee0bce31dc3a7b2315487` |

当前工作区分支`feat/personal-experience-20261207`，HEAD`42347b3e273311271c5a80792831531ad2866ab1`且包含未提交实现；HEAD不能独自代表这些源码身份，应同时保留上表摘要与测试日志。

## 本地转换矩阵

从真实`builtin.Register`读出请求、非流式响应和流式响应各12个有向注册；相同协议由Registry透传。下表“注册”只说明三类入口存在，既有测试仍按具体语义证明，不能扩大成任意模型/CLI版本完全兼容。

| 客户端→上游 | Chat (`openai`) | Responses (`codex`) | Anthropic | Gemini |
| --- | --- | --- | --- | --- |
| Chat | 透传 | 注册 | 注册 | 注册 |
| Responses | 注册 | 透传 | 注册 | 注册 |
| Anthropic | 注册 | 注册 | 透传 | 注册 |
| Gemini | 注册 | 注册 | 注册 | 透传 |

请求转换方向与响应方向相反；不能把单向请求注册误当响应合同。同协议也需保留代理路径的认证、模型、流结束及计费处理，不表示绕过这些步骤。

## 可复用合同与尚需审计的差异

| 边界 | 既有实际测试/来源 | 下一批需补的证据 |
| --- | --- | --- |
| 原生/转换JSON与SSE | `registry_test.go`、`registry_structured_response_test.go`、`registry_codex_*_stream_test.go` | 固定CLI版本及其真实请求字段，不以注册表或模型营销名代替 |
| 工具schema、分片参数和call ID | `registry_stream_toolcalls_test.go`的AllSplitPoints/FunctionCallCompletion、`registry_request_semantics_test.go`、上游快照各方向测试 | 每个采纳差异的固定源文件/提交+脱敏输入+期望输出，明确不支持形状 |
| 推理/签名/usage | UPSTREAM.md已列本地修改；structured response和request semantics测试 | 将文档所列每项本地修补映射到精确回归测试，确认后续同步不会覆盖 |
| 未输出协议拒绝与已输出失败 | `protocol_capability.go`、现代协议子计划及`TestProxy_AutoOpenAIChatDoesNotRetryAfterResponsesStreamCommits`等 | 纯文本错误与普通模型错误的固定原文夹具；只在未提交且明确不兼容时安全回退 |
| 取消与重连 | `proxy_stream_test.go`取消读；`proxy_responses_websocket_test.go`容量/previous_response/客户端断开/撤销/关闭 | 四种客户端固定版本的实际SSE/WS生命周期样本，不能以任意loopback宣称全部CLI已认证 |
| 越界重定向 | `TestSharedUpstreamClientRejectsForeignRedirectBeforeSendingSecrets`及同源/10跳/OAuth客户端测试 | 核对所有协议客户端是否共用同一策略，补未经过共享client的实际调用点 |
| Retry-After/reset | `classifier_rate_limit_test.go`、`classifier_ratelimit_reset_test.go`、`classifier_1308_test.go`时区用例 | 极远将来、无时区、负值/溢出、多个冲突header的上限与优先级，先审计已有分支再新增 |

本次已完成的全仓测试日志`.tmp-l01-native-full.jsonl`包含protocol包231个通过节点、util582个、app3054个。它证明这份工作区的既有测试通过，不说明表中所有下一批证据已具备，也不是L02新测试结果。

## 下一批顺序

1. 固定CLIProxy源提交，按UPSTREAM列出的本地修补建立“原始差异→本地合同→测试”索引；先核对现有快照，避免重复同步。
2. 按用户实际客户端选择固定版本请求/错误样本，建立12方向中实际使用的版本矩阵；无法取得真实样本的格子明确未验证。
3. 针对纯文本错误、reset保护、重定向调用点和WS生命周期优先做缺口审计；若存在可复现偏差，再写独立TDD设计/计划与最小实现。
4. 全链条以脱敏、可重放夹具记录；不自动全量同步，不引入上游认证/路由/动态注册表；不把“当前源码能转换”当成任意CLI/部署兼容保证。

以上仅为只读起点。没有重新运行或安装外部CLI，没有实际模型调用/网络源同步，没有启动新产品实现；L02整体继续未完成。
