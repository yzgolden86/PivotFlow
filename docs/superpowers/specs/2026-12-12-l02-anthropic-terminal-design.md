# L02 Anthropic SSE 非流式聚合终态合同

日期2026-12-12，接续[重放子批](../../research/2026-12-11/L02-replay-corpus-verification.md)与主线L02。用户已授权按文档连续自主推进，沿用inline，不重新询问实现方式或设计审批。

只读探针实际把Anthropic固定SSE截在第三帧（只有文字，无stop_reason/message_stop）和第五帧（有stop_reason，无message_stop），Registry向Chat、Responses、Gemini三种客户端均返回成功JSON终态。根因是本地独有`common/anthropic_response.go`仅检查存在message_start，忽略message_stop；消费者默认补成功。非流式代理在缓冲后直接调用同一Registry路径，不能把EOF或有文字视为完成。

选择在共享SSE聚合根因处验证终态，覆盖三种客户端；相比在三个converter分别拦截，避免语义分叉；相比重写代理流管线，保留现有传输、取消、重试和原生JSON行为。本批只改聚合合同、回归测试与来源记录，无新依赖/网络/CLI认证。

SSE必须单次message_start在内容前、单次message_stop在所有实质输出之后，结束时有非空字符串stop_reason。缺结束、重复开始/结束、结束后文字/usage、DONE提前替代message_stop均返回错误，不能生成成功JSON。ping、注释、空帧可无损忽略；兼容完整结束后的额外DONE。非空stop_reason按原值保留，不添加厂商枚举白名单。保留既有对末尾content_block_stop缺省的兼容，不借机重写块状态机或修改原生JSON验证。

测试采用上一批合成语料，给三种客户端重放每个SSE前缀与错误生命周期，完整回放仍精确包含answer和3/5 usage；真实代理普通API Key上游返回截断SSE时客户端不得收到成功JSON或partial answer。一次独立只读审查后Critical/Important一轮RED→GREEN，Minor延后；全仓Go/vet/build、准确报告执行和来源清单，总账仍31/40。旧官方审计链接/迁移阻塞留档，真实CLI/部署和其余差异不冒称完成。
