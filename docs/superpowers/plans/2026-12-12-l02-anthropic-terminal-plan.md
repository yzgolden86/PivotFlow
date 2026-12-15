# L02 Anthropic Terminal Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 截断或矛盾的Anthropic SSE不能被非流式聚合伪造成成功JSON。

**Architecture:** 在本地共享聚合器验证消息生命周期，Registry和实际代理消费同一结果；原生JSON和流式传输不扩改。

**Tech Stack:** 现有Go标准库、Registry/builtin与仓库HTTP测试工具，无新依赖。

**Spec:** [终态合同设计](../specs/2026-12-12-l02-anthropic-terminal-design.md)。

## Global Constraints

- 当前命名工作区执行，不提交、推送、发布、部署、新建worktree或同步上游。
- 只改SSE聚合终态，不扩大原生JSON、块状态、usage单位或代理重试/取消范围。
- 合成语料不等同真实CLI、账户、部署、DB认证；主线仍31/40。
- 旧确定性审计符号链接/迁移尾空行及来源清单Minor单列，不顺手修复。

## Review Focus

- 只有文字或stop_reason却缺message_stop时，不能默认补stop/completed/STOP。
- 重复开始/结束、内容先于开始、完成后的实质事件不能覆盖已经聚合的消息。
- ping/注释/完整终态后DONE，以及既有省略block_stop的完整响应保持兼容。
- 非空stop_reason保留原值，空值/错误类型不能证明完成；不用未知厂商枚举扩大拒绝范围。
- 实际代理处理截断响应必须在提交客户端成功正文前失败，不能泄露partial answer。

## Task 1: Registry与代理RED到GREEN

**Files:** 新增`internal/protocol/l02_anthropic_terminal_test.go`、`internal/app/l02_anthropic_terminal_test.go`；修改`internal/protocol/cliproxy/common/anthropic_response.go`。

**Interfaces:** `Registry.TranslateResponseNonStream(ctx, Anthropic, client, model, original, translated, raw)`；`NormalizeAnthropicResponse(raw) ([]byte,error)`；`/v1/chat/completions`普通Key本地转换。

- [x] 先写`TestL02AnthropicNonStreamRequiresTerminalSSE`，三客户端覆盖每个非空前缀、缺reason/错误类型、重复开始/结束、内容先于开始、完成后内容/usage和提前DONE；完整/空answer/非空reason及兼容帧正例。Expected: 缺终态错误样本目前真实FAIL。
- [x] 写`TestL02AnthropicTruncatedSSEProxyDoesNotReturnSuccess`，上游只回文字前缀，断言非2xx且客户端无partial answer，完整对照保持200/answer。运行`go test -tags sonic ./internal/protocol ./internal/app -run '^TestL02Anthropic' -count=1 -json`。Expected: 真实代理截断目前错误200，RED。
- [x] 在`aggregateAnthropicSSE`加最小生命周期/终态检查并保留指定兼容。重跑同命令及既有Anthropic JSON/SSE合同。Expected: GREEN，无误改代理传输。

## Task 2: 一次审查与最终证据

**Files:** UPSTREAM、固定差异索引、主账本及`docs/research/2026-12-12/L02-anthropic-terminal-verification.md`。

**Interfaces:** Task1的终态合同、既有语料身份与上游固定commit，不引入新产品接口。

- [x] 一次独立只读限定范围审查，Critical/Important一轮RED→GREEN，Minor只记账。Expected: 无未处理阻断项。
- [x] 全仓`go test -tags sonic ./... -count=1 -json`、vet/build；逐个顶层`validate_report`、链接/主线计数与当前实现摘要。Expected: 终态退出0，无未结束；旧审计失败留档，不伪称全门禁通过。
- [x] 更新UPSTREAM本地独有聚合器合同与来源索引、最终验证和总账，保留未提交证据。Expected: 主线31/40，真实CLI与剩余差异后续清楚。
