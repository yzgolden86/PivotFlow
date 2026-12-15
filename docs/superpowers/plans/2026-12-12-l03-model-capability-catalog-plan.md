# L03 模型能力、来源与价格目录实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在不改变路由授权和模型可调用范围的前提下，提供可追溯的模型能力、变种、价格和运行时观察目录。

**Architecture:** 在现有 `models.dev` 价格快照、CLIProxy 静态能力和路由诊断之上增加只读事实投影。投影层按字段保留来源、时间和未知状态；接口与控制台只读取投影，不触发上游请求或修改权限。

**Tech Stack:** Go、React/TypeScript、现有 Gin/API、Node test runner、Go testing。

**Spec:** [L03 设计](../specs/2026-12-12-l03-model-capability-catalog-design.md)

## Global Constraints

- 不改变 `/v1/models`、令牌白名单、渠道模型或路由候选集合。
- 未知能力不能显示为支持；未知价格不能显示为免费或零价。
- 公开价目、站点价目、本地倍率和实际账单保持不同来源。
- 读取目录不触发上游探测、价目刷新、凭证解密、Key轮询或请求测试。
- 不替换现有路由/别名/价格计算存储；只增加只读投影和展示。
- 真实模型、提供商、账单和部署验证不由合成测试代替。

## Review Focus

- 同名后缀/变种没有显式映射时必须分开，不能共享能力或价格。
- 字段缺失、来源冲突和过期快照必须保持未知/冲突/旧值状态，不能退化成 false 或 0。
- 指定 Key 或客户端协议的结果只能来自现有准入/路由观察，不得反向扩大目录或权限。
- 目录接口和页面读取不得产生外部 HTTP、刷新任务、凭证解密或游标推进副作用。
- 异步价格/证据失败时必须保留已知数据，并提供局部失败状态而不是清空整页。

## Task 1: 定义事实模型与纯投影

**Files:**
- Create: `internal/model/model_catalog_fact.go`
- Create: `internal/model/model_catalog_fact_test.go`
- Create: `internal/app/model_catalog_projection.go`
- Create: `internal/app/model_catalog_projection_test.go`
- Modify: `internal/util/models_dev_catalog.go` only where exported snapshot access is required

**Interfaces:**
- Consumes: existing installed `models.dev` snapshot, `registry.LookupModelInfo`, model alias inventory, and route inventory/diagnostic readers.
- Produces: immutable `ModelCatalogFact`, field-level status/evidence types, deterministic projection and bounded alias/source summaries for Tasks 2–4.

- [x] Write failing tests for explicit variant separation, field-level unknown, unknown price, source conflict, stale retention, and deep-copy immutability.
- [x] Run `go test -tags sonic ./internal/model ./internal/util ./internal/app -run 'TestModelCatalogMetadata|TestProjectModelCatalog|TestCloneModelCatalogFacts' -count=1` and observe failure.
- [x] Implement the pure fact types and projection with explicit source precedence; no network, storage writes, route mutations, or permission changes.
- [x] Run the targeted tests and then `go test ./internal/model ./internal/app -count=1`.
- [x] Record unknown/unsupported/known semantics in `docs/model-testing.md` and preserve uncommitted evidence.

## Task 2: Add read-only catalog API

**Files:**
- Create: `internal/app/admin_model_catalog.go`
- Create: `internal/app/admin_model_catalog_test.go`
- Modify: `internal/app/server.go`
- Modify: `internal/model/model_catalog_fact.go` if response projection needs a bounded DTO

**Interfaces:**
- Consumes: Task 1 projection and existing route/token read helpers.
- Produces: `GET /admin/model-catalog` with deterministic pagination, search, provider, capability/pricing filters, protocol and token scope.

- [x] Write failing API tests for default listing, pagination/search, invalid protocol, missing token, unknown pricing, and no external request side effect.
- [x] Run the targeted API tests and observe failure.
- [x] Register the authenticated read-only endpoint; validate limits and duplicate query parameters using existing conventions.
- [x] Run targeted API tests and `go test ./internal/app -count=1`.
- [x] Document the endpoint and preserve uncommitted evidence.

## Task 3: Add console fact view

**Files:**
- Create: `console/src/pages/modelCatalogPresentation.ts`
- Create: `console/src/pages/modelCatalogPresentation.test.ts`
- Create: `console/src/pages/ModelCatalogPage.tsx`
- Modify: `console/src/api.ts`
- Modify: `console/src/types.ts`
- Modify: `console/src/App.tsx` and navigation entry files as needed
- Modify: `console/src/styles.css` or a focused catalog stylesheet

**Interfaces:**
- Consumes: Task 2 response DTO and existing model route/test navigation.
- Produces: searchable/filterable read-only model facts with stable cards, evidence details, stale/unknown/error states, and links to route/test views.

- [x] Write failing presentation tests for variant separation, unknown/old pricing, capability filters, key/protocol scope and partial failure retention.
- [x] Run the focused Node tests and observe failure.
- [x] Implement pure presentation helpers, API types/reader, page states and navigation without adding mutations.
- [x] Run focused Node tests, typecheck and the existing model-route/model-test suites.
- [x] Preserve the task diff and verification evidence without committing.

## Task 4: Integrated verification and documentation

**Files:**
- Modify: `docs/model-testing.md`
- Modify: `docs/model-routes.md`
- Create: `docs/research/2026-12-12/L03-model-capability-catalog-verification.md`
- Modify: `docs/superpowers/plans/2026-12-07-product-polish-master-plan.md`

**Interfaces:**
- Consumes: Tasks 1–3 tests, API and console artifacts.
- Produces: reproducible verification record, explicit unknown/source boundaries, and an updated L03 ledger without claiming L03 or L02 completion beyond evidence.

- [x] Run targeted Go/console suites and all linked model-route/model-test regressions.
- [x] Run typecheck, frontend build, `go vet`, and the repository’s applicable UI smoke checks.
- [x] Perform a read-only review of the API/page diff and verify no outbound request occurs on catalog reads.
- [x] Update verification docs and the master ledger only after all checks pass.
- [x] Keep L03 unchecked if any required real-provider or deployment evidence remains absent.

最终本地结果：Go 6,717 通过 / 6 跳过 / 0 失败，console 715/715，类型检查、两端构建、vet、合成浏览器 11/11 通过。独立审查两项 Important 经真实 RED→GREEN 修复；原默认十分钟全仓超时和浏览器夹具失败保留。原始 Task 1/2 历史日志不代替最新验证，最终证据与剩余边界见[验证记录](../../research/2026-12-12/L03-model-capability-catalog-verification.md)。
