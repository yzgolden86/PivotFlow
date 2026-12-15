# L02 Reset Contracts Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 固定并修复 reset 的整数溢出、缺少钳制及标准头格式缺口，交付可重放合同和精确验证证据。

**Architecture:** 复用现有 classifier、冷却管理器和一小时上限；测试先行，最小解析修补，不调整协议或重试状态机。

**Tech Stack:** 现有Go标准库、Go测试、真实SQLite；无新增依赖。

**Spec:** [reset设计](../specs/2026-12-11-l02-reset-contracts-design.md)。

## Global Constraints

- 沿用用户已授权工作区；不提交、推送、发布或连接真实上游。
- 合成样本不称为实际CLI/站点实测；不修改CLIProxy快照版本。
- 相对秒数乘法前限制到3600秒；所有新接受的未来reset钳制到已有一小时上限。
- 不更改DAILY_LIMIT_EXCEEDED次日本地午夜例外、1308/1310历史时区或Retry-After作用域。
- L02整体未完成，总账保持31/40；外部兼容与部署证据单列。

## Review Focus

- 有效int64极大秒数是否变成过去、短时或无效截止时间。
- RFC3339偏移、纳秒、无时区及duration是否误解释为本地午夜或Unix秒。
- 多个reset冲突、失效高优先级和同头多值能否使用约定有效值。
- 分类精确时刻是否真正进入冷却管理器，是否误伤其它模型/Key或改变重放。
- 既有每日策略、1308、非429、取消与已输出不重放是否受到回归影响。

## Task 1: 相对reset安全与文案夹具

**Files:** 新增`internal/util/l02_reset_contract_test.go`；最小修改`internal/util/classifier.go`；新增`internal/util/testdata/l02-reset-contracts.json`。

**Interfaces:** 消费`classifyHTTPResponseWithMetaAt(status, headers, body, now)`；保留`HTTPResponseClassification`所有字段，生产`(now, now+1h]`内的有效未来reset。

- [x] 合成JSON夹具固定`reset_seconds=9223372036854775807`/`9223372036`、3600/3601、短秒数、负值/零、Gemini小数duration/超长duration、Codex超大秒数及明确北京时间reset。
- [x] 运行`go test -tags sonic ./internal/util -run '^TestL02' -count=1 -json`，Expected: 溢出/漏钳制场景真实FAIL，短时和异常后备场景可作为既有行为刻画。
- [x] 先限制整数秒再乘；文案复用已有钳制；Expected: 同命令0失败。

## Task 2: 标准reset头与实际冷却消费

**Files:** 继续本批util测试和夹具，修改`internal/util/classifier.go`；新增`internal/cooldown/l02_reset_contract_test.go`；更新`internal/cooldown/manager_test.go`中明确北京时间reset的旧预期以符合新上限。

**Interfaces:** Task1安全秒数解析；既有`parseRateLimitResetHeaders`、`parseAnthropicRateLimitReset`和`cooldown.Manager`决策/实际store。

- [x] 固定RFC3339 Z/偏移/纳秒、两个token细分头、x-reset duration、巨大Unix秒、头优先级/失效回退/同头多值，以及非429和异常值；Expected: 尚未支持格式与巨大Unix输入真实FAIL。
- [x] 实施受约束格式支持并保留旧Unix形状；Expected: util全部目标GREEN。
- [x] 真实SQLite管理器消费超大结构化reset和RFC3339 header，证明模型/Key目标、固定截止与无无关资源惩罚；Expected: 定向cooldown通过。

## Task 3: 回归、独立审查和记账

**Files:** 新增`docs/research/2026-12-11/L02-reset-contracts-verification.md`；更新既有L02审计和主账本；本计划工作区保留证据。

审查Important扩展文件：`internal/storage/sql/cooldown.go`的三个精确截止Set方法及专用序列化助手；`internal/storage/sql/l02_reset_precision_test.go`、`internal/app/l02_reset_contract_test.go`；`internal/storage/channel_cache_additional_test.go`只将缓存测试起始时间固定为整秒，缓存语义与新精度合同分别测试。

**Interfaces:** 消费Task1/2夹具及生产结果；发布本地验证边界，不增加主线完成数。

- [x] 重跑util/cooldown和协议/代理取消、已输出不重放、重定向、WS等目标；Expected: 全部退出0。
- [x] 一轮独立只读审查本批文件/增量；Important先RED再修，Minor记账；Expected: 无未处理阻断项。
- [x] 全仓`go test -tags sonic ./... -count=1 -json`、`go vet -tags sonic ./...`、Go build；用区分大小写的身份统计并逐项确认新增顶层测试真实执行，Expected: 全部退出0且无未结束测试。
- [x] 记录来源摘要、RED/GREEN日志、边界、审查裁定与总账；Expected: 文档链接存在且主线仍31/40。Task3的task-done消费最终JSON报告及指定测试验证器，避免无产品变化时重复整仓运行。

## 最终验收

[完整验证](../../research/2026-12-11/L02-reset-contracts-verification.md)：新增83个Go测试节点，最终全仓6468通过/6跳过/0失败、40包通过/5包无测试，vet及实际构建退出0。独立审查1项Important以真实持久化/selector反例RED→向上取整GREEN关闭，本批Minor0。五个新增顶层与四个既有不重放/取消/重定向顶层由现有报告验证器9/9逐项核实。

延续既有工作区、不提交；保留daily午夜例外、1308历史Local、Retry-After及Decision.Validate元数据不一致，明确持久向上取整最多增加不足一秒。[固定远端来源审计](../../research/2026-12-11/L02-fixed-snapshot-source-audit.md)只读核对99个blob及103个Go文件分类；不复制新上游产品代码、不冒充真实CLI认证。主线仍31/40。
