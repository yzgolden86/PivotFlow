# L01 适配器失败与局部保留验证

日期：2026-12-11。关联：[主计划](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)、[设计](../../superpowers/specs/2026-12-11-l01-provider-contracts-design.md)、[子计划](../../superpowers/plans/2026-12-11-l01-provider-contracts-plan.md)、[原生资产来源核对](L01-native-asset-source-audit.md)。本批新增行为契约测试，产品逻辑未改，不增加40项整体完成数。

## 实际行为证据

- 四个真实管理adapter各收到本地HTTP401、403、HTML挑战、404、429和无效JSON；验证错误分类、原HTTP状态、失败无余额、只GET、有界请求，429保留Retry-After且只发送一次。另测OpenAI-compatible模型Key的真实401及余额unsupported不触发管理请求。合计30个新增provider测试节点，首次即通过。
- 真实临时SQLite上先完整发现两个Key及对应模型/渠道，再分别做部分失败和全部失败。旧模型事实保留为stale，原来源/LastSeenAt/CreatedAt保留，成功Key的新事实仍可查看；人工停用账号及manual渠道保留。公开错误检查调用真实siteTaskPayload投影，不用内部原文冒充公开DTO。
- 补充另一组仍为projected、启用中的自动渠道序列。失败后binding/channel身份、active/enabled和旧模型保留；部分成功Key的原渠道更新到新模型；全部失败不改变两个渠道。手动与自动序列合计6个新增app测试节点。

四个新增顶层测试共36个测试节点。适配器层是真实HTTP边界，app层复用已有adapter double驱动真实持久任务；两类证据不合并声称真实上游端到端恢复。

## 审查与测试有效性

Bernoulli独立只读审查返回Critical 0、Important 1、Minor 4。Important是测试覆盖缺口：原测试只断言manual渠道，而自动清理会跳过manual，不能保护失败的自动供给。现已独立覆盖projected渠道，并验证测试能捕获真实代码错误：

1. 正常代码的自动渠道新测试通过，见`.tmp-l01-projected-supply-baseline.jsonl`。
2. 临时将未解析Key从activeProjectionKeys排除，测试在真实持久binding变inactive处失败，见`.tmp-l01-projected-supply-mutation-red.jsonl`，命令退出1。
3. 恢复产品源码后，手动/自动两组6/6通过，见`.tmp-l01-projected-supply-final.jsonl`。`site_control.go`的SHA-256与变异前完全一致；临时反例没有留在产品代码中。本批没有声称产品存在或修复了自动清理缺陷。

第一次保留测试因直接要求内部task.Error不含原始详情而失败，见`.tmp-l01-provider-retention-first.jsonl`。追溯后改为对实际公开siteTaskPayload JSON的白名单行为断言；既有内部错误策略未改。这是测试对象纠正，不宣称产品RED→GREEN。

## 门禁与原始日志

所有原始日志位于仓库上级目录。

| 检查 | 实际结果 | 日志 |
| --- | --- | --- |
| 新provider矩阵 | 30/30，首次通过 | `.tmp-l01-provider-contract-first.jsonl` |
| 任务保留、权威空集合、别名保留和公开任务投影回归 | 9/9（含首组3个新增app节点） | `.tmp-l01-provider-retention-final.jsonl` |
| 审查补强后手动/自动任务保留 | 6/6 | `.tmp-l01-projected-supply-final.jsonl` |
| 审查前全仓Go | 退出0；6,333通过、6跳过、40包通过/5包无测试 | `.tmp-l01-provider-full-final.jsonl` |
| 审查补强后全仓Go | 退出0；6,336通过、6跳过、0失败；40包通过/5包无测试，无未结束测试；既有报告验证器确认两项指定新测试真实执行 | `.tmp-l01-provider-reviewed-full.jsonl` |
| `go vet -tags sonic ./...` | 首轮、最终轮均退出0 | `.tmp-l01-provider-vet-final.log`、`.tmp-l01-provider-reviewed-vet.log` |
| 文档本地链接与diff检查 | 9份文档117处本地链接全部存在，diff退出0；既有迁移尾部空行排除 | 定向链接检查及`.tmp-l01-provider-diff-warnings.log` |

本批无前端或产品行为改动，沿用上一[能力子交付](L01-account-capabilities-verification.md)已通过的console704/704、typecheck、前后端构建及8/8合成浏览器结果，不冒称本批重复执行。最终程序仍为相同产品源码/构建资源，临时反例已恢复。

## 延后的Minor和边界

四项覆盖Minor已记账：失败后再次成功恢复时人工停用的独立序列；旧/新观察时间的明确区间断言；provider模型Key测试对全部管理方法/声明的覆盖；错误响应带有看似有效数值时仍不输出余额的反例。先前能力子交付的未知provider本地细分、save_pending入口说明两项Minor仍单列，不宣称审查零保留项。

六个跳过项与上一全仓门禁相同，均不计为通过。没有新增依赖、公开接口、生产操作、提交、推送或发布。真实DB/站点版本/部署/72小时/7日结果不由本地契约测试证明。

固定New API提交的六个源码文件已读取并归档身份，原生额度、显示换算、付款资产和上游reset边界见[来源核对](L01-native-asset-source-audit.md)。尚未实现原生事实持久化或新增资产UI，L01整体保持未完成，总账仍30/40。
