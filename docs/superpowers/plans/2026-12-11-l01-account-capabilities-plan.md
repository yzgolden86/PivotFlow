# L01 Account Capabilities Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在现有凭证编辑器展示账号能力和基于持久证据的安全恢复步骤。

**Architecture:** 独立管理员只读快照，复用 adapter、credential/outcome 元数据。独立前端读取不影响原编辑器，不触发上游动作。

**Tech Stack:** 现有 Go/Gin、React/TypeScript、node:test；不新增依赖。

**Spec:** [账号能力设计](../specs/2026-12-11-l01-account-capabilities-design.md)。

## Global Constraints

- 保留既有改动，不提交/推送/发布/生产操作。
- 读取只读，不发送上游，不兑换/补存，不改变手工启停。
- 固定白名单 DTO，不序列化秘密/哈希/代际/上游原文；未知不报健康。
- 本子任务不计 L01 全项完成；原生资产/重置事实单列。

## Review Focus

- 旧代际/多账号恢复记录混入，读状态失败时误报可安全刷新。
- 适配器能力被当成已验证、模型Key被赋予管理能力、停用账号被自动启用。
- 已知候选只在内存或持久 pending 时被忽略、unknown兑换被提示重兑。
- 管理Token权限扩大、原始错误/凭据/代际进入JSON或UI。
- 账号快速切换、取消、超时/迟到与局部错误导致旧数据或阻塞手工恢复。

## Task 1: 后端快照

**Files:** 新增 `internal/app/l01_account_capabilities.go`、`l01_account_capabilities_test.go`，修改 `internal/app/server.go` 一条 GET 路由。

**Interfaces:** `buildAccountCapabilities(ctx context.Context, account *model.SiteAccount, site *model.Site, now time.Time) accountCapabilitySnapshot`；`handleAccountCapabilities(*gin.Context)`。内部 DTO 与上述设计字段一致。

- [x] 真实临时 SQLite 与五种 adapter 夹具、带密封凭据/兑换记录的行为测试先 RED，明确缺失 API/行为。
- [x] 最小只读投影及路由实现，固定白名单和unknown/权限边界，目标 `go test -tags sonic ./internal/app -run '^TestL01' -count=1` 至 GREEN。

## Task 2: 编辑器局部展示

**Files:** 新增 `console/src/pages/AccountCapabilities.tsx`、`accountCapabilityReader.ts`、`accountCapabilities.css`、`l01AccountCapabilities.test.ts`；修改 `console/src/types.ts`、`console/src/api.ts`、`console/src/pages/AccountsPageV2.tsx`。

**Interfaces:** `SiteAccountCapabilities` DTO；`getSiteAccountCapabilities(id, signal)` GET；局部组件 `AccountCapabilities({ accountId })`。加载行为抽取到 `.ts` 供真实延迟/取消测试。

- [x] 实际展示/生命周期失败测试先 RED：固定中文、错误/未知、账号隔离、8秒超时、取消/迟到不串数据、只GET。
- [x] 实现并挂接原编辑器；目标 node 测试 GREEN，typecheck/console test/build 通过。

## Task 3: 审查与整合

- [x] 一轮独立只读审查，Important先RED再修；不重审已关闭G02。
- [x] 相关Go/全仓门禁、局部合成浏览器、文档链接和真实构建验证，记录未测项。
- [x] 同步 L01 子交付与总账，原生资产/重置等保持未完成。

## 执行账本

Ruling: 使用现有管理员端点和编辑器局部只读展示 — 主线已授权持续实施，避免重复定义平台矩阵或凭证状态机 — 会多一次有界只读请求，局部失败仍可手工恢复。

Pre-flight: 后端固定DTO→TypeScript类型→渲染；只从当前账号密文/刷新代际读取恢复记录，读不到不推断none；源字段为声明/本地凭证/站点观察三类。

Ruling: 读取器文件改名为 `accountCapabilityReader.ts` — Windows/TypeScript 下原 `accountCapabilities.ts` 与组件 `AccountCapabilities.tsx` 触发 TS1261 大小写路径冲突 — 代价仅为内部文件名与原计划不同，无外部接口变化。

Ruling: 当前 Refresh Token 的持久 started/unknown/rejected 记录按账号和 Token generation 解释，不以随机密文封装作为同一 Token 的身份 — 与实际兑换执行路径的 claim 规则一致；pending 仍受当前密文条件约束，已保存/被取代的候选不能提示再次保存或重兑 — 代价为少数同 Token 候选已保存场景仍保守提示新会话替换。

当前状态：Task 1–3 已完成。[最终验证](../../research/2026-12-11/L01-account-capabilities-verification.md)：全仓Go 6,300通过/6跳过/0失败，目标Go 29个测试节点、console 704/704、typecheck、前后端构建、vet及实际构建资源的8/8合成浏览器场景均已通过；截图已检查桌面与390px窄屏。总账仍30/40，L01整体未完成。

## 独立审查与修复

Bernoulli 只读审查返回 Critical 0、Important 2、Minor 2。两项 Important 均已完成真实 RED→GREEN：同一 Refresh Token 重封装后仍保留 started/unknown/冷却保护，包含已保存与被取代 pending；成功 envelope 缺数据/嵌套字段/枚举错误及同步读取异常均落入局部错误面板，手工输入可继续。审查后不重新派发审查，最终门禁统一收口。

Minor 延后并保留：未知 provider 提前返回时缺少独立本地锁定/pending 细分；`save_pending` 文字未指明账号列表的既有补存重试操作。前者保守显示未知，后者未新增自动动作。

本轮一次复验出现夹具 `site_name_exists`，原因是 Windows 下 `UnixNano()` 不能保证紧邻创建唯一；站点测试名改用既有随机任务 ID，旧失败日志保留，不改产品创建逻辑。

## 验证边界

只使用本地临时 SQLite、真实适配器声明与禁止网络的夹具，以及真实构建资源上的合成 Chromium。实际 Go 二进制已构建，未启动它连接真实上游。真实 MySQL/PostgreSQL、部署/上游版本、原生资产单位、上游实际重置时间、72小时/7日不由本子交付证明。Node MockTimers 的 ExperimentalWarning 如实保留。
