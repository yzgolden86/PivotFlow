# L02 Replay Corpus Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 交付四协议可重放语料、十二方向行为矩阵及静态模型来源核对。

**Architecture:** 真实Registry/builtin合同测试消费手工语料；模型JSON只读来源比对，产品逻辑仅因复现失败而修改。

**Tech Stack:** 既有Go测试、标准库JSON、现有gjson用法、固定CLIProxy归档；无新增依赖。

**Spec:** [语料设计](../specs/2026-12-11-l02-replay-corpus-design.md)。

## Global Constraints

- 当前工作区执行，不提交、推送、发布、新建worktree或全量同步。
- JSON合成语料不能冒称CLI真实捕获，已安装版本不能当兼容认证。
- 不恢复静态目录被删除条目、不扩大可调用模型和价格结论。
- 仅实际失败才改产品；行为刻画和受控错误变异分开记账，变异结束须原字节恢复。
- L02整体仍未完成，主线31/40；前端无变更不重复构建。

## Review Focus

- request和response方向相反时是否把错误转换器当作通过证据。
- stream=false是否被强制true，Gemini/Responses的summary是否丢失或泄露到错误协议。
- tool call ID、参数对象、工具结果和schema是否在成对回合中失配。
- SSE文字非空但没有终态/usage，或重复终态是否被误判成功。
- 来源比较是否漏字段/顺序或把静态模型记录当运行时授权/实际支持。

## Task 1: 固定语料与十二方向请求

**Files:** 新增`internal/protocol/testdata/l02-replay-v1.json`、`internal/protocol/l02_replay_contract_test.go`；记录`docs/research/2026-12-11/L02-replay-corpus-verification.md`。

**Interfaces:** `Registry.TranslateRequest(from,to,model,raw,stream)`；从四种输入分别转换其它三种协议，使用固定期望的文本、call ID与参数。

- [x] 增加十二方向×两种stream的请求矩阵，另加Gemini→Responses的stream/summary和逆向控制字段合同。运行`go test -tags sonic ./internal/protocol -run '^TestL02Replay' -count=1 -json`，Expected: 存在偏差时真实FAIL，否则记行为刻画。
- [x] 如发现真实失败先修最小根因；若既有行为均满足，对漏summary/强制stream做受控变异证明测试能RED，恢复原文件摘要后GREEN。Expected: 正式源码不残留变异。

## Task 2: JSON与SSE响应及目录来源

**Files:** 扩展同一语料/测试；更新`internal/protocol/cliproxy/UPSTREAM.md`方向说明；新增`docs/research/2026-12-11/L02-model-catalog-source-audit.md`。

**Interfaces:** Task1语料加载与固定协议身份；`Registry.TranslateResponseNonStream`/`TranslateResponseStream`；静态源tree/blob与本地JSON。

- [x] 每个上游响应转向其它三客户端，校验固定可见文本、3输入/5输出token和目标终态，SSE使用独立state。Expected: 12 JSON+12 SSE通过，失败保留原始输出定位。
- [x] 固定归档JSON与tree blob匹配，逐组比较本地所有字段/顺序，列出仅两条删除与未消费分组；校验Lookup副本隔离/未知模型及实际level合同。Expected: 不补回数据、不扩大能力。
- [x] 根据两方向真实行为纠正UPSTREAM summary说明，保留同步commit/date与许可证。Expected: 文档与实际测试一致。

## Task 3: 独立审查与最终门禁

**Files:** 记录本批证据、更新L02差异索引和总账；工作区保留日志/摘要/审查包。

**Interfaces:** 消费Task1/2执行结果；固定本地语料版本和四协议通过矩阵，不作外部CLI认证。

- [x] 一次独立只读审查本批文件；Important先RED→GREEN修复，Minor记账。Expected: 无未处理Critical/Important。
- [x] 全仓`go test -tags sonic ./... -count=1 -json`、vet、Go build，逐个新增顶层测试验证真实运行；执行既有快照审计并如实裁定旧阻塞。Expected: 测试/构建退出0，无未结束。
- [x] 检查文档链接、语料来源/实现摘要与主线计数；task-done可消费刚完成的最终JSON。Expected: 总账31/40，范围边界准确。
