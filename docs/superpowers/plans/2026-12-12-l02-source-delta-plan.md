# L02 Source Delta Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 重建完整来源，并完成共享代码19文件/52hunk的语义和测试索引。

**Architecture:** 产品代码只读；从已固定归档重建diff，以当前终态清单约束身份，分组核对后进行完整性验证。

**Tech Stack:** 既有Python标准库取证、Go protocol测试、Markdown记录，无新依赖。

**Spec:** [差异索引设计](../specs/2026-12-12-l02-source-delta-design.md)。

## Global Constraints

- 当前工作区执行，不提交、推送、发布、部署、新建worktree或同步新版本。
- 固定commit `2b9a9d23d2226efdea25d9710f217208cb52ff8b`；原始blob核对在任何归一化之前。
- 产品源码、测试、UPSTREAM和许可证只读；不修旧Minor或官方审计既有阻挡。
- 来源/语义索引不等同所有行为证明，不以合成测试代替真实CLI/部署；主线31/40。

## Review Focus

- 归一化不能隐藏业务字段变更；六种import替换必须明确列出。
- 完整来源包含41个生产差异、20个测试差异、4个独有文件；本批19文件/52hunk全覆盖，另46文件/255hunk待验不能算完成。
- 删除的上游运行时依赖不能被误记为纯格式；测试适配不能被误记为原样复制。
- 测试入口必须逐个确实存在且通过，不能用不存在或跳过的名称充数。
- Task 1取证时校验本地代码与冻结清单相同；schema修复后的续审消费历史diff，不认证全部当前源码身份，旧摘要不外推CLI认证。

## Task 1: 重建来源并归类全部差异

**Files:** 本计划SDD内`build-audit.py`、`source-audit.json`、全部分文件diff、`support-audit.json`；未返回的两组转换器输出不计交付。

**Interfaces:** 已保存commit/tree/tar；终态子批`final-source-manifest.json`；记录字段`path`、`hunks`、`summary`、`tests`、`limits`，测试用Package/Test精确身份。

- [x] 重建99个原始blob、103文件分类和每个不同文件的diff；断言产品与终态清单完全相同，真实tree来自commit对象。Expected: 99匹配、103分类、旧文件未变化，生成可复核身份。
- [x] 归类support组，逐项列保留原因/合同及覆盖不足；两组转换器未返回证据，关闭并单列后续。Expected: 本批19文件/52hunk无遗漏，46文件/255hunk明确待验，无产品修改。
- [x] 运行索引完整性负向控制，删除文件或hunk、指定不存在/跳过测试时必须拒绝；恢复真实索引再验证。Expected: 负向拒绝、真实完整索引通过。

## Task 2: 验证、审查和总账

**Files:** 新增`docs/research/2026-12-12/L02-source-delta-audit.md`，更新固定差异索引与主账本，本计划SDD最终验证。

**Interfaces:** Task1机器索引及精确测试引用；当前源码清单和`.tmp-l02-terminal-final.jsonl`完整终态。

- [x] 运行`go test -tags sonic ./internal/protocol/... -count=1 -json`并收取退出0；逐个validate_report检查映射测试，现有完整日志覆盖app等外部引用。Expected: 无失败/未结束，跳过单列。
- [x] 与已确认的schema同根修复合并一次独立只读范围审查；Critical/Important一轮补证据，Minor只记账。Expected: 所有结论有来源，不把局部覆盖写成全部正确。
- [x] 核对修复前冻结身份、文档链接/主线计数/定向diff检查，写最终报告与总账，task-done以historical模式消费旧证据。Expected: 只读审计子交付完成，旧源码不冒称当前，L02继续未勾选、31/40。

## Continuation: Converter Delta Audit

**Scope:** 延续固定快照，只读完成此前明确待审的46个转换器文件/255个hunk。每个hunk分类并记录实际行为、固定来源、真实测试引用与未覆盖边界；不把“存在测试”写成全面覆盖，不改产品代码。

**Interfaces:** 消费本计划SDD `source-audit.json` 与 `diffs/`；四份分组JSON沿用 `path`、`hunks[{id,category,reason}]`、`summary`、`tests[{package,test}]`、`limits`。测试引用必须属于当前源码且在本轮完整protocol JSON测试日志中通过。类别沿用 `boundary_normalization`、`wire_contract`、`runtime_exclusion`、`test_adaptation`、`comment_only`。

### Task 3: Claude 转换器差异

**Files:** Create `.superpowers/sdd/2026-12-12-l02-source-delta-plan/claude-audit.json`；只读Claude转换器固定diff和本地测试。

- [x] 覆盖claude路径下11个差异文件、62个hunk；逐hunk分类并记录可观察差异、确切测试及局限。Expected: 11/62无遗漏、每文件至少一条有效测试引用、无产品代码改动。
- [x] 校验JSON结构、hunk ID与来源索引一致；运行`go test -tags sonic ./internal/protocol/... -count=1`。Expected: 文件/测试引用均有效，目标套件通过，跳过项单列。

### Task 4: Codex 转换器差异

**Files:** Create `.superpowers/sdd/2026-12-12-l02-source-delta-plan/codex-audit.json`；只读Codex转换器固定diff和本地测试。

- [x] 覆盖codex路径下15个差异文件、77个hunk；逐hunk分类并记录可观察差异、确切测试及局限。Expected: 15/77无遗漏、每文件至少一条有效测试引用、无产品代码改动。
- [x] 校验JSON结构、hunk ID与来源索引一致；运行`go test -tags sonic ./internal/protocol/... -count=1`。Expected: 文件/测试引用均有效，目标套件通过，跳过项单列。

### Task 5: Gemini 转换器差异

**Files:** Create `.superpowers/sdd/2026-12-12-l02-source-delta-plan/gemini-audit.json`；只读Gemini转换器固定diff和本地测试。

- [x] 覆盖gemini路径下11个差异文件、59个hunk；逐hunk分类并记录可观察差异、确切测试及局限。Expected: 11/59无遗漏、每文件至少一条有效测试引用、无产品代码改动。
- [x] 校验JSON结构、hunk ID与来源索引一致；运行`go test -tags sonic ./internal/protocol/... -count=1`。Expected: 文件/测试引用均有效，目标套件通过，跳过项单列。

### Task 6: OpenAI 转换器差异与总账

**Files:** Create `.superpowers/sdd/2026-12-12-l02-source-delta-plan/openai-audit.json`；更新`docs/research/2026-12-12/L02-source-delta-audit.md`与本计划SDD验证证据、总账子交付记录。

- [x] 覆盖openai路径下9个差异文件、57个hunk；逐hunk分类并记录可观察差异、确切测试及局限。Expected: 9/57无遗漏、每文件至少一条有效测试引用、无产品代码改动。
- [x] 汇总四组并验证总计46文件/255hunk、测试身份和本轮Go报告；运行`go test -tags sonic ./internal/protocol/... -count=1 -json`并校验完整终态。Expected: 无失败/未结束；skip如实单列；全部转换器hunk均有逐项审计。
- [x] 记录一次独立只读审查，更新总账；核验文档链接、修复后/冻结前身份边界与31/40。Expected: 不把固定快照语义索引写成真实CLI/提供商/部署验证，不勾选L02总项。

**Task 6 audit correction:** H02的上游旧侧使用长度切片，固定快照本地侧已经改为显式`data:`判断并将其它非空URL写入`fileData`。确认来源文件SHA与冻结清单、当前HEAD一致后，不对产品代码重复修复；新增精确URL行为测试，只作为保护现有本地转换行为，不代表真实Gemini端接受证明。
