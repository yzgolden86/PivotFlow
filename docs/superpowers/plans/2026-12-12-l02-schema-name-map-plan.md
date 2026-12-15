# L02 Schema Name Map Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Gemini工具schema清洗区分名字映射与schema节点，保留合法同名参数。

**Architecture:** 在共享`isPropertyDefinition`恢复固定上游纯分类语义，三条Registry请求路径继续使用相同清洗器。

**Tech Stack:** 既有Go标准库、GJSON和现有protocol/builtin，无新依赖。

**Spec:** [schema合同设计](../specs/2026-12-12-l02-schema-name-map-design.md)。

## Global Constraints

- 必须先完成固定差异审计Task1的来源/范围冻结；该审计Task2与本批最终门禁共同收口，不修其它发现或旧Minor。
- 当前工作区执行，不提交、推送、发布、部署、新建worktree或同步新版本。
- 只修改共享名字映射分类，保留其余ref/union/description清洗流程及提供商范围。
- 固定来源commit `2b9a9d23d2226efdea25d9710f217208cb52ff8b`；不改同步commit/date/LICENSE，不回写修复前审计。
- 本地合同不等同真实上游/CLI/部署证据；总账31/40，L02不勾选。

## Review Focus

- 名为properties的属性内schema必须清洗，而属性自己的名字不能被删除。
- 连续名字映射奇偶、schema前缀和转义属性名不误分类。
- `$defs`等其它名字映射也应保留作者名字；非名字节点继续按原流程处理。
- 三入站转换与两种stream使用同一清洗结果；required和description不意外丢失。
- 修复仅恢复固定上游共享分类，不引入运行时或改变无关工具/响应行为。

## Task 1: 分类与Registry失败先行

**Files:** 新增`internal/protocol/cliproxy/util/l02_schema_contract_test.go`、`internal/protocol/l02_schema_contract_test.go`；修改`internal/protocol/cliproxy/util/gemini_schema.go`。

**Interfaces:** `isPropertyDefinition(path string) bool`；三个既有`CleanJSONSchemaFor*`函数；`Registry.TranslateRequest`三入站转Gemini。

- [x] 写`TestL02SchemaNameMapClassification`，断言连续名字映射奇偶、前缀、转义路径；写`TestL02SchemaKeywordCleaning`、`TestL02SchemaKeywordNamedPropertiesSurvive`，分别断言schema关键字去除、作者同名参数保留。Expected: 真实分类与清洗缺口FAIL，常规控制继续通过。
- [x] 写`TestL02GeminiSchemaNameMapContract`，三入站×两种stream，分别检查schema关键字/合法同名属性、required、description。运行`go test -tags sonic ./internal/protocol ./internal/protocol/cliproxy/util -run '^TestL02(Schema|GeminiSchema)' -count=1 -json`。Expected: 三条真实Registry路径均RED。
- [x] 仅恢复固定上游名字映射关键字集合与尾部奇偶分类。重跑目标命令及protocol/...。Expected: GREEN，既有普通工具合同保留。

## Task 2: 独立审查、最终门禁和总账

**Files:** UPSTREAM本地合同说明、新增`docs/research/2026-12-12/L02-schema-name-map-verification.md`，来源索引和主账本，本计划SDD证据。

**Interfaces:** Task1测试合同、修复前固定差异索引与新源码清单。

- [x] 一次独立只读审查，Critical/Important一轮RED→GREEN，Minor只记账。Expected: 无未处理阻断项。
- [x] 全仓`go test -tags sonic ./... -count=1 -json`、vet/build，收取终态并逐个validate_report核对新增顶层，记录准确统计与当前SHA。Expected: 退出0，无未结束节点；跳过与旧审计阻挡单列。
- [x] 更新来源和最终验证/总账，task-done消费完整证据；不重复运行无关前端。Expected: 当前修复完成，旧审计身份不变，L02继续未完成、31/40。
