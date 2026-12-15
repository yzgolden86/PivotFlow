# L02 固定快照差异语义审计

日期2026-12-12，Asia/Shanghai。关联：[设计](../../superpowers/specs/2026-12-12-l02-source-delta-design.md)、[计划](../../superpowers/plans/2026-12-12-l02-source-delta-plan.md)、[原始来源](../2026-12-11/L02-fixed-snapshot-source-audit.md)、[冻结时点终态实现](L02-anthropic-terminal-verification.md)、[修复后验证](L02-schema-name-map-verification.md)、[主账本](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。本记录前半部分的旧diff和修复前测试属于schema修复前冻结时点；后文转换器续审另引用当前工作区的最终protocol测试日志。两类证据均不宣告全部差异安全。

## 来源身份与方法

继续审计已保存的CLIProxyAPI固定commit `2b9a9d23d2226efdea25d9710f217208cb52ff8b`，不重新同步。真实tree从提交对象取得，为`e0511108bb3dcf21b2f1186508c603c1d32174cf`；已保存recursive-tree响应顶层sha为commit身份，单列保存，不能当tree对象SHA。旧审计清单不回写，其已记录身份限制仍适用。

从原始tar字节按Git blob算法再次核对99项，全部匹配保存的tree条目。冻结时点103个本地Go文件分为14生产/24测试仅import换行相同、41生产/20测试仍有差异、4本地独有。该时点61个差异与4独有文件共307个hunk，全部产生单文件diff。归一化仅CRLF→LF及六种锚定import行的模块前缀替换，不对业务字段或注释全文替换。

机器来源索引为`.superpowers/sdd/2026-12-12-l02-source-delta-plan/source-audit.json`，SHA256 `8d99b93ae5ebdc823bd66f8857307ba3e980a8d481590c1a4d482fdb293a9e11`。全部分文件diff、support索引与四组转换器索引均保留在同一目录；support阶段的旧记录只描述当时尚未完成转换器语义索引的状态。每条审计记录保存冻结时点本地SHA、来源blob、hunk类别与原因、确实存在的测试及覆盖不足。仅完成归类不能证明所有变更必要、每行都被特定断言覆盖或全部输入兼容。

## 审计发现与取舍

support组确认一项Important：`util/gemini_schema.go`的`isPropertyDefinition`相对固定上游退回到`.properties`后缀判断，把名为`properties`的属性内schema也当作作者命名映射；其中`propertyNames`等字段因此绕过现有清洗。相邻测试同时删掉固定上游的三项针对性回归，不能解释为性能排除或本地线合同适配。

只读`schema-probe.go`使用合成schema，经公开清洗入口及真实Registry三个请求方向（Chat/Anthropic/Responses→Gemini）均成功返回仍含`propertyNames`的请求。原始输出为同目录`schema-probe.json`。这证明修复前的本地清洗合同缺口；未连接真实提供商，不声称实际观察到提供商HTTP400。该只读取证阶段未修改产品；随后[同根TDD子批](L02-schema-name-map-verification.md)恢复分类，原始错误输入、旧diff及旧源码摘要保留，不回写为修复后数据。

在最初共享support阶段，完成support组19个文件、52个hunk的逐项归类；当时claude/codex/gemini/openai共46文件、255个hunk只保留已重建diff，语义仍待验。原并行两组没有返回可验证输出，已关闭，不计作当时的独立审查或已完成索引。随后转换器续审在本文后段单独记录，不回写这段历史状态。优先处理已真实复现的schema问题，避免等待完整表格拖延根因修复。

support索引区分运行时排除、注释/布尔等价改写、错误文本大小写、JSON/SSE线合同与测试适配；错误文本变化不算字节等价，删除输出断言也不一律认作正常适配。四组转换器沿用相同分类，其中`comment_only`也包括不改变运行语义的import分组或顺序重排；删除运行时依赖、改变测试断言或改变协议字段不能归入该类。`common/bytes`、`common/claude_system`及provider兼容枚举主要为注释/格式；签名清洗去掉上游logrus日志，thinking只保留纯类型/转换；两个本地独有role/function-name helper与静态模型包装分别记录实际合同及覆盖不足。

## 验证与边界

修复前只读阶段新运行`go test -tags sonic ./internal/protocol/... -count=1 -json`已收取退出0，日志为仓库上级`.tmp-l02-source-delta-protocol.jsonl`，1,077 pass/3 skip、17包pass/5包无测试。19文件/52hunk完整，34个测试引用逐个`validate_report`通过；缺文件、缺hunk、不存在测试和实际skip引用四种负向全部拒绝，已开始的测试和包均有终态。原始`verification.json`及task-done日志记录当时当前源码的校验，后续`--historical`只检查冻结证据，不再声称旧源码等于现有工作区。

取证时快照与终态子批清单相同，其SHA256为`5ab9fb5ae794513f5f436916f98aa0529e711764cd8080fadd5b1b5278792170`；前一批完整Go6,625 pass/6 skip及vet/build只属于该修复前身份，不记成本批新执行或修复后全仓门禁。修复后的schema源文件、UPSTREAM及两份新增测试以[后续验证及新清单](L02-schema-name-map-verification.md)为准。三个签名真实样本测试缺环境实际skip，不能引用为通过；其它Windows权限及MySQL集成跳过仍在原完整日志单列。

官方快照脚本的既有Windows发现链接和`migrate.go:1006`尾空行阻挡未改，既有来源元数据Minor及零block正例Minor不顺手修。本批没有安装CLI、模型调用、真实数据库、部署或长期观察结论，L02继续未勾选，主线31/40。

## 独立范围审查

本审计与同根schema修复共同完成Peirce一次只读范围审查：核对19/52与46/255计数、摘要及范围表述，没有重复审计19文件每个语义或重算99blob。审查指出旧报告误称当前源码等于修复前冻结身份，现已用实际失败检查后修正文档，并把历史消费显式标为`current_identity_checked=false`；不再归属为当前源码证明。修复本身及新测试的另一Important也已失败先行补齐，详见[修复后验证](L02-schema-name-map-verification.md)。

分组索引数量措辞与来源身份联动消歧；其它名字映射公开清洗保名覆盖为延后Minor。独立审查未背书46个待验转换器或全部support语义，全部Declined逐项裁定在schema计划SDD的`review-findings.md`，没有第二轮审查。

## 转换器差异续审（2026-12-12）

后续任务3–6消费同一冻结`source-audit.json`及单文件diff，只读完成原先未审的转换器差异。分组索引：`claude-audit.json` 11文件/62hunk、`codex-audit.json` 15/77、`gemini-audit.json` 11/59、`openai-audit.json` 9/57，合计46文件/255hunk；各hunk均记录类别、可观察语义/改动原因、对应测试和覆盖限制。共享验证器逐文件比对固定来源路径、hunk ID、diff SHA、测试函数存在性及当前protocol JSON测试报告，并分别核实每个测试通过；四组共110个唯一测试引用。

最终全套 `go test -tags sonic ./internal/protocol/... -count=1 -json` 退出0：1,135 pass/3 skip，17个包通过、5个无测试。3项skip与原有环境限制仍按Go报告处理，未计作通过。110个唯一测试引用已由`verify-converter-audits.py`逐一对照`.superpowers/sdd/2026-12-12-l02-source-delta-plan/task-6-final-tests.log`复核；该日志SHA256为`d1d3b445101d8c5e1eaa3f97dcf7637feaf1ef5eadee941295aad666bb24028a`，与`.superpowers/sdd/2026-12-12-l02-source-delta-plan/converter-verification.json`中的`report_sha256`一致，且`findings`为空。机器汇总及来源SHA保存在同一JSON；其`current_source_identity_checked=false`明确表示这次是冻结快照审计，未把全部当前工作区再验成同一身份。仅对Gemini Responses图片转换文件做了有目的的SHA抽查，结果与冻结manifest匹配。

审查过程中曾把该Gemini图片差异hunk的上游旧代码侧误读为本地快照侧；回读完整diff并核对该文件的source-audit SHA、终态manifest SHA、工作区文件SHA及HEAD后确认：固定快照本地侧已经采用显式`data:`判断，普通非空URL输出`fileData`，这一差异正是修复路径，并非本地残留Important缺陷。随后新增`TestConvertOpenAIResponsesRequestToGemini_RemoteImageURLUsesFileData`锁定该固定本地行为并纳入最终protocol测试报告。此测试不代表真实Gemini API对任意URI的接受性，provider行为仍未验证；故撤回先前误记的finding，不改生产代码。

本续审覆盖差异语义归类，不证明每个变更都必要、所有协议输入都安全，亦不等于当前整个工作树身份、上游CLI版本矩阵、真实提供商、数据库、部署或长期运行验证。审核仍保留此前零block正例、旧来源元数据Minor与官方快照脚本既有Windows链接/尾空行阻挡；L02不勾选，主线仍31/40。

## 续审独立范围复核

Godel（`01a268c9-e05a-78b1-97b6-eee384c20b55`）完成本续审的独立只读审查，核对四组46文件/255hunk、运行排除/测试适配与边界归一化说明，返回Critical 0、Important 1、Minor 2。Important是新增图片测试引用与旧`task-6-tests.log`不一致；主执行者重跑protocol并重新生成汇总后，110个引用均在`task-6-final-tests.log`通过，报告SHA与最终日志一致，机器汇总无findings。两项Minor随同证据同步澄清历史状态和import重排类别。此前共享support/schema审查者Peirce与本续审审查者分开记录。

审查未认证当前工作树全部身份、真实CLI、提供商、部署或长期运行。unsigned Claude thinking转`reasoning_content`只记录为既有转换行为，不替真实提供商或隐私策略作新背书；本批不扩大其使用范围。修复后的检查由主执行者执行，没有追加第二轮独立审查。
