# L01 Native Quota Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将可追溯的New API原生额度持久化并在现有账号面板只读展示，准确说明上游重置未知。

**Architecture:** 可选snapshot/outcome事实沿既有journal/receipt链进入主库最新观察表，能力GET投影本地事实，前端复用既有读取生命周期。

**Tech Stack:** 既有Go/SQL/React/TypeScript与测试工具，无新依赖。

**Spec:** [设计](../specs/2026-12-11-l01-native-quota-design.md)。

## Global Constraints

- 不提交、不推送、不发布、不新建分支；保留全部既有工作区修改及SDD证据。
- 不整体格式化`internal/storage/migrate.go`，保留既有尾部空行。
- 仅New API整数JSON token、精确安全整数范围；保留既有余额历史口径。
- 旧事件JSON/hash不变；原生写入与receipt同一事务，混合读取主库。
- 不发额外上游请求，不将本地时区等同上游reset；24小时仅为观察新旧阈值。

## Review Focus

- 原始小数/指数/越界在float舍入后被误当精确整数。
- AnyRouter委托NewAPI导致未审计平台继承原生语义。
- 带失败的snapshot泄漏看似成功的原生值，或缺字段覆盖旧事实。
- 新表写失败、ACK丢失、旧事件回放及乱序出现部分提交或事实回退。
- 数据库读取失败/无凭证、过期时间及本地时区被展示为确定资产或上游重置。

## Task 1: 原生解析与原子存储

**Files:** `internal/model/site_native_quota.go`及测试、`internal/model/site_outcome.go`、`internal/site/provider/l01_native_quota_test.go`、`internal/site/provider/{provider,newapi,anyrouter}.go`、`internal/storage/schema/site_native_quota.go`、`internal/storage/sql/site_native_quota.go`、`internal/storage/l01_native_quota_test.go`、`internal/storage/{migrate,site_store,hybrid_site}.go`、`internal/storage/sql/site_outcome.go`。

**Interfaces:** `SiteNativeQuota{Quantity,Unit,Source,Protocol}`及`Validate() error`；snapshot/outcome可选`NativeQuota`；`GetSiteAccountNativeQuota(context.Context,int64)(*model.SiteAccountNativeQuota,error)`返回含`Fact *SiteNativeQuota,ObservedAt,CheckedAt`的最新本地记录。仅ApplySiteOutcome可写。

- [x] 写真实HTTP测试`TestL01NativeQuota*`，断言0/负数/安全上下界准确，缺失/null/字符串/小数/指数/越界unknown，失败不带事实、一次GET、AnyRouter不继承。运行目标测试确认RED；实现严格原始token解析后GREEN。
- [x] 写固定旧payload/hash、新字段校验及SQLite原子回滚/重复冲突/重开/乱序/失败缺失保留/混合主库读取测试。运行`go test -tags sonic ./internal/model ./internal/storage -run '^TestL01NativeQuota' -count=1`确认RED；按设计实现后GREEN。
- [x] 相关provider/model/storage回归通过；记录实际RED/GREEN而非将既有行为刻画称为修复。

## Task 2: 服务传播与本地只读说明

**Files:** `internal/app/l01_native_quota_test.go`、`internal/app/l01_native_quota.go`、`internal/app/{l01_account_capabilities,site_checkin,site_control,site_daily_balance}.go`。

**Interfaces:** 消费Task1存储与可选事实；能力DTO新增`native_asset`及`checkin_reset`。`current/stale/unknown/unavailable`状态遵守24小时和checked/observed水位，GET不调用provider。

- [x] 先写真实刷新/采样与journal重启/确认丢失测试，覆盖失败携带值不可保存；`go test -tags sonic ./internal/app -run '^TestL01NativeQuota' -count=1`确认RED。
- [x] 将balanceOutcome/refresh/sample成功事实串入现有结果链，失败显式清除候选。追加能力DTO本地投影，读库错误局部unavailable，实际reset未知；GET和状态边界测试GREEN。
- [x] 运行相关R07/L01/日采样测试；确认旧余额历史和人工启停不变。

## Task 3: 面板展示与最终验收

**Files:** `console/src/pages/{AccountCapabilities.tsx,accountCapabilityReader.ts,l01AccountCapabilities.test.ts}`、`console/src/types.ts`、`scripts/l01_account_capabilities_smoke.py`、新验证文档及总账。

**Interfaces:** 消费Task2可选DTO；既有老响应兼容，新字段坏值仍局部报错；沿用当前渲染与取消流程。

- [x] 实际组件渲染/reader测试先RED，验证0/负数、新旧/未知/读失败、缺可选字段兼容、无凭空币种和reset。实现后目标GREEN。
- [x] 全console、typecheck、build，构建资源浏览器桌面/窄屏/异常回归；全仓Go、vet及二进制构建收取终态。
- [x] 一次独立只读审查，Important按RED→GREEN修复并复验，Minor记账延后。
- [x] 记录命令/日志/计数/限制，检查文档链接和diff，核对L01总验收并更新总账。

## 执行裁定

Ruling: 继续使用当前已授权功能分支和全部未提交工作区，不建立新worktree、提交或删除SDD记录 — 跨批实现依赖当前工作区 — 代价是审查必须明确本批文件与既有改动边界。

Pre-flight: Task1的可选事实/存储供Task2消费；Task2的可选DTO供Task3消费。所有新增字段尾部omitempty/可选，旧journal和旧前端夹具继续兼容；无未决接口冲突。

## 验收结果

[最终证据](../../research/2026-12-11/L01-native-quota-verification.md)：新增49个Go节点，解析/存储32、服务17；本批有真实RED→GREEN，旧hash和既有journal适配属于原行为刻画。全仓Go6,385通过/6跳过/0失败、console707/707、typecheck、前后端构建、vet及14/14构建资源浏览器通过。独立审查无Critical/Important，两项Minor延后：unavailable缺就地重试按钮；前端current与服务端时间水位缺交叉校验。已有6项Minor继续保留。L01本地交付验收完成，真实平台/数据库/部署边界保持独立，累计31/40。
