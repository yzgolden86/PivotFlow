# L02 Gemini schema 名字映射修复验证

日期2026-12-12，Asia/Shanghai。关联：[设计](../../superpowers/specs/2026-12-12-l02-schema-name-map-design.md)、[执行计划](../../superpowers/plans/2026-12-12-l02-schema-name-map-plan.md)、[修复前差异审计](L02-source-delta-audit.md)、[上批终态验证](L02-anthropic-terminal-verification.md)、[主账本](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。本批实现、一次独立审查及一轮修复、最终全仓门禁已完成；L02整体继续待验。

## 根因与失败先行

固定来源为CLIProxyAPI commit `2b9a9d23d2226efdea25d9710f217208cb52ff8b`。共享schema清洗器的`isPropertyDefinition`在本地快照退回到简单`.properties`后缀判断，同固定上游的三项针对性回归也被删除。名为`properties`或`record.properties`的作者参数，其schema节点会被误当作名字映射，导致本应按既有规则清理的`propertyNames`、`additionalProperties`残留。

只读probe先在公开清洗器和Registry三条入站转换重现；正式Go回归`.tmp-l02-schema-red.jsonl`再次真实退出1。分类9个子例、三种公开清洗模式的嵌套/转义schema、Chat/Anthropic/Responses三入站×两种stream×两种异常schema均出现预期失败。合法同名参数保留控制原本通过，避免用删除全部同名字符串掩盖根因。临时SDD回归日志只作前置证据，正式包执行单独留档。

最小修复恢复固定上游的五类名字映射关键字：`properties`、`patternProperties`、`dependentSchemas`、`$defs`、`definitions`。复用现有GJSON路径拆分和反转义，只看尾部连续关键字奇偶，奇数为作者名字映射，偶数为schema节点。没有重写ref/union/description清洗流程、改变提供商支持或分别修三个转换器。

## 合同与已取得门禁

- `TestL02SchemaNameMapClassification`检查空路径、连续名字映射奇偶、嵌套前缀、其它名字映射与转义属性名。
- `TestL02SchemaKeywordCleaning`检查三个已有公开清洗模式的数组、名为properties的参数、深层嵌套和转义名字。
- `TestL02SchemaKeywordNamedPropertiesSurvive`检查作者选择的`propertyNames`、`patternProperties`参数在根/嵌套层均保留。
- `TestL02GeminiSchemaNameMapContract`在三条真实Registry请求路径及两种stream核对schema清洗、同名参数、required、type与description。

修复后`go test -tags sonic ./internal/protocol/... -count=1 -json`实际退出0，日志为仓库上级`.tmp-l02-schema-protocol-green.jsonl`，1,134 pass/3 skip、17包pass/5包无测试；本批新增57节点，四个新增顶层分别经`validate_report`通过。已开始的测试和包均有终态。

本轮`go vet -tags sonic ./...`与`go build -tags sonic -o ../.tmp-l02-schema-final.exe .`均已收取退出0；补齐审查断言后vet再次退出0。二进制SHA256为`e78fcf52c71fe96b42f21c57c907421dbde215e6d5471584a2a672ad1d2145ae`。

最终全仓`go test -tags sonic ./... -count=1 -json`会话6200已收取退出0，完整日志仓库上级`.tmp-l02-schema-final.jsonl`。按大小写敏感Package/Test统计6,682 pass/6 skip/0 fail、40包pass/5包无测试；所有已开始测试和包均有终态。新增57个测试身份与四个新增顶层均验证通过，前一终态批全部测试身份和pass/skip结果保持相同。完整日志SHA256 `0d1b39787978dcb6514df465b8852ce92440b0010bf3e8789dc71c00d7ce5b29`。

本计划SDD的`final-source-manifest.json` SHA256为`6c6412145f489f0c798fbc63821b78910bf7f7e1fe034a79b6f4fdc454d0d7c3`，相对终态批冻结清单仅schema helper与UPSTREAM改变，再增加两份本批测试。schema生产源SHA256 `087ef3284fddcdd7bf010b01c4922a7da34d42edee7fdaa205acedc8e30e0bfe`，新清单同时保留固定上游schema原Git blob及旧清单摘要。验证结果为同目录`final-verification.json`，含四个必跑顶层的逐项`validate_report`、六份文档链接和31/40计数；定向diff与三个相关Go文件格式检查通过。

## 来源、审查与边界

UPSTREAM只补恢复合同说明，不改同步commit/date/LICENSE。修复前来源审计的103文件/307hunk、19个已审support文件/52hunk及46个待验转换器是历史身份；本批新增util测试后快照Go文件为104，新的实现清单与旧清单相连，不能改写旧diff或冒称旧审计对应新字节。

Peirce一次独立只读范围审查无Critical、两项Important、两项Minor，未发现范围内产品实现错误。两项Important已一轮取证关闭：原Registry断言能接受根required删除/错误成员的输出变异，新增数组及全部成员断言后同变异18个叶子真实RED，移除变异后GREEN；来源报告的过期当前身份断言经真实失败检查后明确冻结时点与后续清单，原diff不回写。具体日志及所有Declined裁定保留在本计划SDD的`review-findings.md`，不再追加审查。

两项Minor中，分组数量措辞与Important来源身份同一句联动消歧，未另开产品修复；其它名字映射的公开清洗集成保名覆盖延后。补断言后的protocol全包再次退出0，仍1,134 pass/3 skip，四个新增顶层均通过。首轮完整Go已退出0，但编译的是补断言前测试，保留为`.tmp-l02-schema-pre-review-full.jsonl`；最终完整Go已重新执行并通过，不把旧测试版本日志绑定到新断言源码。

官方快照verify.sh --tests本轮实际退出1，仍为既有Windows发现链接不是symlink及`migrate.go:1006`尾空行，脚本未进入测试阶段。没有修复这些无关阻挡，也未把Go独立通过写成官方审计通过。

未发真实提供商请求，不能把本地清洗缺口写成现场HTTP400或固定CLI认证。没有前端变更，不重复前端门禁；真实CLI/部署/数据库/长期证据和其它转换器差异仍分别待验，主线31/40，L02不勾选。
