# L02 Gemini schema 名字映射合同

日期2026-12-12，修复[固定差异审计](../../research/2026-12-12/L02-source-delta-audit.md)确认的`schema-name-map-regression`。用户已授权按总纲自主推进；只在该审计Task1完成来源/范围冻结后进入产品改动，审计Task2与同根修复一并完成一次独立范围审查和最终证据；不扩改其它发现或旧Minor。

只读probe使用`{"type":"object","properties":{"properties":{"type":"object","propertyNames":{"type":"string"}}}}`，公开清洗器及Chat/Anthropic/Responses→Gemini三条Registry请求均残留schema关键字`propertyNames`。根因`isPropertyDefinition`退回简单后缀判断，同固定上游的三项回归也被删除。必须区分作者选择的属性名与同名schema关键字；不能通过按字符串删除所有`propertyNames`解决，否则会删掉用户的合法参数名。

选择恢复固定commit中纯转换的名字映射分类：沿已存在的GJSON路径拆分/反转义helper，只检查尾部连续的`properties`、`patternProperties`、`dependentSchemas`、`$defs`、`definitions`名字映射关键字，奇数为名字映射，偶数为schema节点。前缀不影响分类。已有清洗器继续决定删除字段和description提示，现有重放/结构化输出不改。

各转换器分别拦截会导致三条路径不一致；整体JSON Schema walker重写扩大范围；按固定上游恢复共享根因最小且可追溯。本批新增direct分类/三个公开清洗模式及Registry三入站×两种stream的针对性断言，先真实失败后恢复分类。非法schema、通用ref/union重写、工具名碰撞和Antigravity运行时不扩展；调用既有Antigravity命名的纯清洗函数只锁定其保留合同，不新增提供商支持。

验收必须同时去掉schema节点中的不支持关键字，保留用户选择的同名参数、required、description和常规schema字段；基线合法普通工具不改。一次独立审查后完成全仓Go/vet/build和精确必跑节点验证，文档标注修复前审计身份与新实现身份，不回写旧diff，L02整体仍未完成、31/40。
