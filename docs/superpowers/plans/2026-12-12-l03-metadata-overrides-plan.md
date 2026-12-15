# L03 人工元数据覆盖实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 补齐模型事实的可追溯人工覆盖、并发保护与恢复来源值。

**Architecture:** 复用权威系统设置及精确 CAS 保存有界覆盖文档；只读投影最后叠加人工字段，专用管理员接口和局部编辑器不接入数据面。

**Tech Stack:** Go/Gin、既有 SQL/HybridStore、React/TypeScript、Node test runner、Playwright；不增加依赖。

**Spec:** [设计](../specs/2026-12-12-l03-metadata-overrides-design.md)

## Global Constraints

- 覆盖不改变授权、模型清单、别名、路由候选、协议转换或计费。
- 缺省为继承，unknown 不推断，人工来源与底层来源分开，时间服务端生成。
- revision 墓碑、最近 10 次历史、最多 512 模型、1 MiB 文档、32 KiB 请求、最多 20 档价格。
- 权威源读取；精确 CAS 至多尝试 3 次；冲突/主库已提交镜像降级/提交未知分别呈现。
- 保留整个既有脏工作树；不提交、推送、部署或请求真实提供商。
- 完成子计划不自动勾选整个 L03；现场证据单列。

## Review Focus

- 同模型清除后的旧编辑和跨模型写入不能发生 ABA 或丢失更新。
- malformed/重复 JSON、极端数字与未知价不能变成支持或免费。
- Hybrid 本地镜像落后/故障时不得作为 revision 权威，不把已提交报告失败回滚。
- 人工覆盖不得泄漏到结算或扩大令牌/路由范围；恢复来源不能删除原始快照。
- 编辑器冲突、网络确认丢失、切模型/关闭后迟到不得串数据或自动重发。

## Task 1: 有界覆盖合同与持久 CAS

**Files:** `internal/model/model_catalog_override{,_test}.go`、`internal/storage/model_catalog_overrides{,_test}.go`、`internal/storage/migrate.go`。

**Interfaces:** 产出 `CatalogOverrideFields`、`CatalogOverrideRecord`、`ReadModelCatalogOverrides`、`SaveModelCatalogOverride`；通过 `ConfigurationSource` 和既有 CAS，不扩展 Store。

- [x] 编写行为测试：继承/未知/false、合法/非法价目、精确身份、清除后 revision、同/跨模型竞争、重启、主库/镜像分歧与失败。
- [x] 运行 `go test -tags sonic ./internal/model ./internal/storage -run 'TestCatalogOverride|TestModelCatalogOverride' -count=1` 观察 RED。
- [x] 实现严格验证、默认保留设置、权威读取、CAS、历史和大小限制。
- [x] 运行同一目标测试并记录 GREEN；增加不重放未知提交结果和安全 revision 上限回归。

## Task 2: 专用 API 与事实叠加

**Files:** `internal/app/admin_model_catalog_override{,_test}.go`、`internal/app/model_catalog_override_projection{,_test}.go`、`internal/app/admin_model_catalog.go`、`internal/app/server.go`。

**Interfaces:** 消费 Task 1 的保存/读取；产出设计中的 GET/PUT 和只作用于事实的 `ApplyModelCatalogOverrides`。

- [x] 先测未授权、严格请求/重复键、409、损坏/失败、清除、变种/别名隔离、零价和能力筛选、准入/计费/外部请求不变。
- [x] 运行目标 API/投影测试观察 RED（新增仅人工事实与 GET 版本合同）。
- [x] 实现专用路由、脱敏错误、manual 来源和可选摘要；通用设置仍禁止修改。
- [x] 运行目标测试，记录 GREEN；专用设置注册、主数据库存储和无准入/计费副作用有测试。

## Task 3: 控制台编辑与恢复

**Files:** `console/src/pages/ModelCatalogOverrideEditor.tsx`、`modelCatalogOverrides{,.test}.ts`、`l03ModelCatalog.test.ts`、`ModelCatalogPage.tsx`、`modelFacts.css`、`console/src/{api,types}.ts`；浏览器脚本。

**Interfaces:** 使用 Task 2 API，读取复用 `useReadSnapshot`；写入显式一次，局部草稿不落盘。

- [x] 表单继承/未知/价目及 revision payload、人工来源标识的 Node 行为测试。
- [x] 实现局部编辑器、保存/清除、历史、409/不确定结果重读、失败草稿保留和迟到隔离；新增仅人工事实入口，阻止保存时关闭。
- [x] 构建后的 16 个合成浏览器场景通过，含手机暗色/分档缓存价/409/不确定提交/显式撤销/阻止迟到关闭。
- [x] 完整 console 721/721、全量 typecheck/build 最终通过；首轮弹层契约断言未同步的失败已修正并复跑。

## Task 4: 审查、最终验证与总账

**Files:** 用户文档、`docs/research/2026-12-12/L03-metadata-overrides-verification.md`、本计划、总账及本批 `.superpowers/sdd` 证据。

**Interfaces:** 所有 Task 1–3 的行为与证据。

- [x] 一次独立审查本批增量；一项 Important（保存中弹层可关闭）与一项 Minor（分档缓存价缺输入）已修复并加浏览器/表单回归。
- [x] 完整 Go JSON 6,736 通过/6 跳过/0 失败、console 721/721、typecheck、vet、Go/前端构建和 16/16 构建资源浏览器均通过；首次全量 Go 的消费者注册缺口已修复并重跑。
- [x] 更新用户文档、验证记录、源码/结果摘要并同步总账；不增加完成率，不重复已完成门禁。

用户已持续授权按总账自主推进，沿用 inline 执行；不新增确认关卡，不作 git commit。
