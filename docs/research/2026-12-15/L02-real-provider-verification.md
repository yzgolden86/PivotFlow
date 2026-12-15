# L02 真实供应商接入验证

2026-12-15 按代表性模型抽测完成 [L02 验收](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。以下结果来自隔离实例。站点地址、凭据、请求标识和调用日志均留在本地。

## 抽测范围

两个 OpenAI 兼容站点 A、B 分别发现 11、50 个模型，网关 `/v1/models` 汇总返回 61 个。抽测 9 个模型，覆盖 OpenAI、DeepSeek、Qwen、GLM、Kimi、MiniMax 六个模型家族。抽样结果仅适用于此次实际调用的组合。

| 检查项 | 结果 |
| --- | --- |
| 四种客户端协议 | 非流式 4/4，流式 4/4。验证 HTTP 状态、SSE 类型、增量拼接与终态事件 |
| 工具调用与结果回传 | 两个站点均通过。扩展验证覆盖 Anthropic 和 Gemini 工具回传 |
| 客户端取消 | 流式中途取消记录为 `outcome=canceled` 和 `final_status=499`，未触发渠道冷却 |
| 无效下游令牌 | 返回 401，未创建请求轨迹 |
| 未知模型 | 返回 503，轨迹为 `outcome=error`，上游调用次数为 0 |

## 修复和复验

Gemini 请求仅包含 `functionResponse` 时，转换器曾额外生成一条空 `user` 消息，导致上游返回 400。新增两项回归测试，修复后真实工具回传得到 `PF_TOOL_DONE`。当轮全仓 Go 测试 7,188 通过、7 跳过，`go vet` 通过。

[固定版本 CLI 矩阵](L02-acp-permission-verification.md)使用独立的模拟上游，23/23 通过。真实站点抽测未覆盖原生 Anthropic 或 Gemini 供应商、全部模型版本、真实 CLI 到供应商的完整链路、WebSocket、限流或计费。后续按运行反馈补充样本。
