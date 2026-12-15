# L02 reset 契约与最终验证

日期：2026-12-11。关联：[设计](../../superpowers/specs/2026-12-11-l02-reset-contracts-design.md)、[执行计划](../../superpowers/plans/2026-12-11-l02-reset-contracts-plan.md)、[固定快照来源与差异](L02-fixed-snapshot-source-audit.md)、[主账本](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

本批完成本地reset子合同：先限制相对秒数再转换duration，避免巨大int64溢出；在构造Unix时间前限制未来范围；Gemini/Codex和明确北京时间的文案reset统一使用既有一小时上限；补Anthropic RFC3339及OpenAI duration头。亚秒deadline经真实持久化与选路验证，存储向上取整，避免提前恢复。

## 输入、作用域与来源

- Anthropic requests/tokens/input-tokens/output-tokens reset支持明确时区RFC3339（含偏移与纳秒），兼容旧Unix秒；无时区日历时间不猜测。
- OpenAI requests/tokens/project-tokens及通用x-reset支持正duration，兼容旧Unix秒；负值、零、无法表示的整数/duration跳过并保留既有退避。
- 优先级为unified → Anthropic requests → tokens → input-tokens → output-tokens → OpenAI requests → tokens → project-tokens → 通用x-reset。同头多值取首个有效未来值，失效高优先级可回落。unified保留Unix秒合同。
- 精确header只在原有429分支生效；不会把401变成限流。已有固定reset禁止无效的兄弟Key回退，模型reset与独立Key回退仍按原配置；真实SQLite验证未冷却其它模型/Key或整个渠道。
- 分类值保留精确纳秒、最多一小时；秒级数据库对有效未来的显式渠道/Key/模型截止向上取整，最多延长不足一秒，整秒保持不变。通用`timeToUnix`、数据库列和旧指数退避Bump未改。

2026-12-11实际HTTP200读取以下官方来源副本。它们固定了本次读取内容，不代表固定CLI发布版本或真实站点响应。

| 来源 | 保留副本（仓库上级） | SHA256 |
| --- | --- | --- |
| `platform.claude.com/docs/en/api/rate-limits.md`，说明RFC3339及token细分头 | `.tmp-l02-claude-rate-limits.txt` | `44d25ba1071fe6cf008d7172c6fa3adb13c805378e45d002365c00e638e01804` |
| `developers.openai.com/api/docs/guides/rate-limits`，requests=1s/tokens=6m0s/project-tokens=3s示例 | `.tmp-l02-openai-rate-limits.txt` | `9d36185cbbc3fc1505476445bea49188ff9dd4eff48ce88a6f164942cd20f975` |
| Go固定`go1.26.10/src/net/http/header.go`，辅助核查HTTP时间定义 | `.tmp-l02-go-http.txt` | `b4fa959c3db03d4ca67a487b3cbb25dcefecea45ca3dd10fef13cfc32fa6d80d` |

Context7解析工具本次返回`fetch failed`，没有可用结果；按官方固定源码/已使用的标准库API继续，无新增依赖。

可重放夹具：`internal/util/testdata/l02-reset-contracts.json`，SHA256 `29379a4ef427a7a1cf39e70a525cf0bde643d91bd7e352275c9cbaa7004a844b`，明示`synthetic-regression-contract`。它记录固定now、原始JSON数字、header值和手工推导的期望时刻，不能当作实际上游捕获。

## RED → GREEN及审查

| 关口 | 实际结果 | 证据（仓库上级） |
| --- | --- | --- |
| 相对reset初始反例 | 10失败/16通过节点；含9个失败叶场景。MaxInt64变过去、18446744074秒变0.290448384秒、漏钳制均真实复现 | `.tmp-l02-relative-red.jsonl` |
| 相对reset最小修复 | 26/26通过；原本通过项如实记为行为刻画 | `.tmp-l02-relative-green.jsonl` |
| 头格式/巨大Unix/落库最终RED | 26失败/42通过节点，含新增格式与旧北京时间预期；首轮新测试误用`Decision.Validate`的两项失败单列，不冒称产品修复 | `.tmp-l02-headers-red-final.jsonl`、此前`.tmp-l02-headers-red.jsonl` |
| 头格式/落库GREEN | 68/68，含67个新增节点和1个调整预期的旧测试；util/cooldown整包另通过 | `.tmp-l02-headers-green.jsonl`及计划task-done日志 |
| 独立审查 | Dalton只读审查：Critical0/Important1/Minor0；Important为亚秒持久化截断，接受并修复 | 本计划工作区`review-package.md`、`progress.md`及审查返回 |
| 亚秒缺口RED | 修正测试接口误用后的真实反例：13失败/3通过；渠道/Key/模型均下截断，两个真实selector场景提前返回候选 | `.tmp-l02-precision-red-final.jsonl`；初轮编译失误另留`.tmp-l02-precision-red.jsonl` |
| 亚秒修复GREEN | 85/85：本批新增83节点+2项旧回归。`Decide → ApplyEffect → store → filterCooledChannelsAt`在精确截止前1ns仍排除模型、其它模型可用、持久截止恢复；不使用sleep | `.tmp-l02-precision-green.jsonl` |

审查发现的一项Important已完成一次RED→GREEN修复及全仓复验，无未处理Critical/Important，本批Minor0。没有二次复审，不将主代理复验写成独立复审结论。

## 最终门禁

使用既有GOCACHE/GOTMPDIR，实际执行并收取退出码：

```powershell
go test -tags sonic ./... -count=1 -json
go vet -tags sonic ./...
go build -tags sonic -o ../.tmp-l02-reset-final.exe .
```

| 门禁 | 最终结果 | 证据（仓库上级） |
| --- | --- | --- |
| 全仓Go | **6468通过/6跳过/0失败**；40包通过/5包无测试，未结束0 | `.tmp-l02-reset-final.jsonl` |
| 新增测试 | 5个顶层测试及其子场景共**83个通过节点**；既有验证器逐项确认5个顶层真实执行 | `.tmp-l02-reset-report-verification.json` |
| 核心回归 | protocol231、util640、cooldown194、app3057、storage/sql365通过；已输出不重放、客户端取消、取消不冷却及越界redirect四个顶层逐项核实 | 同上及完整最终日志 |
| vet / 实际Go构建 | 退出0 / 退出0 | `.tmp-l02-reset-vet-final.log`、`.tmp-l02-reset-build-final.log` |
| 最终二进制 | SHA256 `5a48d6a2eb666dcf7541e0380e44f9c27bc6a1f71bcab25375964e6b4f201db2` | `.tmp-l02-reset-final.exe` |
| diff与文档 | 本批四个已跟踪文件diff-check退出0；本批文档链接与主账本checkbox单独核实 | 计划最终记录 |

跳过项仍为2个Windows权限、3个缺失native签名样本、1个无DSN的真实MySQL integration。无前端改动，本批未复跑console/typecheck/browser；最近L01的707/707前端和14/14浏览器仅作为此前证据，不当本批新结果。审查前6452通过的日志保留但不作为最终版本结论。

## 裁定、代价与待推进项

1. 沿用用户授权工作区、不提交/推送/发布；HEAD不能代表未提交源码，审查限定本批增量并保留摘要。证据工作区不删除。
2. 保留`DAILY_LIMIT_EXCEEDED`次日本地午夜策略、1308/1310历史Local解释及Retry-After既有作用域；它们不在此次格式/溢出修复中重设计，因此不能声称所有配额都最多一小时或已知上游时区。
3. 既有`Decision.Validate`会把源/目标截止元数据当成多种副作用；正常消费由`Effect`选择一类，新增真实落库验证通过。旧验证器不一致未修，不扩大成决策结构重写。
4. 北京时间明确reset现受一小时上限约束，可能在较长上游截止前再次尝试；持久向上取整最多额外等待不足一秒，以保证不提前恢复。
5. 新格式与持久化证据仅为本地/SQLite，不认证真实MySQL/PostgreSQL、外部CLI或部署站点；最终全仓/构建由主代理执行，不归独立审查者背书。
6. 固定CLIProxy远端原始blob核对已从“起点”推进至99个匹配、103个Go文件分类和差异索引；41个生产文件的全部差异语义、静态模型JSON来源及实际CLI版本矩阵仍需继续。源审计只读，无上游同步。

本子计划完成，L02整体保持未完成，主线仍**31/40**。下一批按固定差异索引完善CLI请求/错误样本及stream/summary、模型数据来源核对；G02/O08现场验证与L03–L08继续保留。
