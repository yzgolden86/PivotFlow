# L01 Provider Failure Contracts Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用真实HTTP和持久任务行为固定L01上游错误分类与失败保留边界。

**Architecture:** 复用四种管理adapter、只读模型adapter、真实SQLite及已有投影测试设施；补网络边界和失败前后状态，发现偏差后做最小修复。

**Tech Stack:** 现有Go测试/httptest、SQLite；无新依赖和公开接口。

**Spec:** [契约设计](../specs/2026-12-11-l01-provider-contracts-design.md)。

## Global Constraints

- 不提交、推送、发布或连接真实站点/生产。
- 合成HTTP响应必须标明来源边界，不能称为实际部署或固定上游版本实测。
- 不新增自动启停、不以错误清空模型、不重新建设凭证恢复状态机。
- L01整体仍未完成，总账30/40；原生资产/重置事实单列。

## Review Focus

- 所有管理adapter的401/403是否被误判为不支持，或错误响应携带成功余额。
- HTML挑战、缺接口、非JSON与429是否混为认证自然到期。
- GET失败是否触发未授权POST或无界请求/重新登录。
- 单key失败是否清掉旧模型和已有渠道，或把部分结果当完整快照。
- 手工停用是否在失败恢复后被自动启用，旧事实是否保留来源与观察时间。

## Task 1: 真实适配器失败矩阵

**Files:** 新增`internal/site/provider/l01_failure_contract_test.go`。

**Interfaces:** 真实`SiteAdapter.RefreshAccount`、`OpenAICompatible.ListModels`及可选`CheckinMethodProvider`；已有错误码/HTTP状态不变。

- [x] 合成HTTP401/403/HTML/404/429/无效JSON表驱动行为测试；只GET、次数有界、无失败余额；运行`go test -tags sonic ./internal/site/provider -run '^TestL01' -count=1`，逐例比较结果。
- [x] 如有偏差先保留RED再修复；已满足项记录为既有行为刻画，不伪造RED。复用缺用户ID与签到/模型分类既有测试并验证。

## Task 2: 局部模型失败保留

**Files:** 新增`internal/app/l01_provider_contract_test.go`，必要时最小修改`internal/app/site_control.go`。

**Interfaces:** 真实账号/站点/模型/投影持久化，现有多key adapter夹具与`refreshAccount`任务路径。

- [x] 先保存完整模型事实/投影，再令一key失败并更新另一key；断言旧事实stale、来源/时间保留、新事实可见、旧投影/人工启停保留。目标`go test -tags sonic ./internal/app -run '^TestL01Provider' -count=1`。
- [x] 仅对真实失败修复，目标GREEN后相关包回归；既有权威空集合/别名保留测试一并复验。

## Task 3: 审查与证据

- [x] 一轮独立只读审查；Important先RED再修，Minor记账。
- [x] 目标/全仓Go和vet，文档链接检查；无前端行为改动时不重复前端构建。
- [x] 同步证据与总账，并归档原生资产/重置固定来源核对。

## 执行裁定

Ruling: 本批先验证适配器和局部失败的既有合同，再接入新资产事实 — 原生数据需要独立来源和持久观察链，不能从旧USD余额反推 — 代价是L01整体仍分批交付。

Pre-flight: Task1使用真实provider网络边界；Task2使用已有adapter夹具驱动真实持久任务；两者不改变共享公开接口。

Task1新增30个测试节点首跑通过，Task2两种真实持久任务序列通过。旧内部task.Error保留的详细消息不属于公开DTO，首次测试断言对象纠正为实际`siteTaskPayload`投影，旧失败日志保留，不冒称产品修复。未修改产品逻辑。

原生资产与重置固定来源核对已形成[研究记录](../../research/2026-12-11/L01-native-asset-source-audit.md)：六个固定提交文件及Git blob/本地副本摘要，确认quota不能从旧美元余额反推、进程本地日期不能证明部署时区。持久原生事实与UI尚未实现。

## 最终结果

[完整证据](../../research/2026-12-11/L01-provider-contracts-verification.md)：四个新增顶层测试共36节点通过；审查发现的自动渠道保留覆盖缺口已补，临时错误变异真实RED、恢复原产品源码后GREEN，文件摘要确认无产品改动残留。最终Go6,336通过/6跳过/0失败、40包通过/5包无测试，vet退出0，9份文档117处本地链接和排除既有迁移尾空行的diff检查通过。

独立审查Minor4项延后：失败后恢复成功的人工启停序列；新旧时间区间断言；模型Key对全部管理方法/声明覆盖；带数值错误响应的无余额反例。上一能力子交付的2项Minor分别保留，不写成零保留问题。

本子计划完成，L01整体仍需原生资产/重置事实交付，总账30/40。
