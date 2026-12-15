# L01 原生额度与签到重置来源核对

后续状态：该审计确定的New API最小边界已完成[原生额度持久化与展示验收](L01-native-quota-verification.md)。下文“尚未实现”保留为审计当时状态，不再代表当前进度；其它平台/实际部署/付款资产/reset的未知边界继续有效。

日期：2026-12-11。关联：[主计划](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)、[既有缺口](../../superpowers/plans/2026-12-11-l01-existing-capabilities-audit.md)、[provider契约计划](../../superpowers/plans/2026-12-11-l01-provider-contracts-plan.md)。本次为固定源码协议核对，不是某个用户部署的现场观测。

## 固定来源

从仓库已有`docs/research/2026-12-07/market-source-index.json`选定QuantumNous/new-api提交`6e40d9a639ff048ac4e0ac6634b724a8c16215cb`，没有请求“最新版本”或把main变化写成发布能力。GitHub该提交的tree和下列原文已分别读取，公开源码请求HTTP200；原文保存在仓库上级`.tmp-l01-newapi-*-source.go`，tree为`.tmp-l01-newapi-source-tree.json`。

| 固定文件 | Git blob SHA-1 | 本地UTF-8研究副本SHA-256 |
| --- | --- | --- |
| [controller/misc.go](https://github.com/QuantumNous/new-api/blob/6e40d9a639ff048ac4e0ac6634b724a8c16215cb/controller/misc.go) | `0669dc49990f4a70b89897a7d416c493dbdda35f` | `f7f5dd8f35206915f330c52669448c0a94d7916a45d5dada0afaf6ca95d2e570` |
| [controller/user.go](https://github.com/QuantumNous/new-api/blob/6e40d9a639ff048ac4e0ac6634b724a8c16215cb/controller/user.go) | `130cfcc7075fc14593f151f5de518bd8ae3a00c7` | `e1b9c2ea4d6dfa9bb4249a79a976102c2391b117021b5893ce1c755a41235e7c` |
| [controller/checkin.go](https://github.com/QuantumNous/new-api/blob/6e40d9a639ff048ac4e0ac6634b724a8c16215cb/controller/checkin.go) | `c0dd7690dd4fdab4dd283a176110d45adb25e520` | `e8f492fca3947238d2256f6cac26df75b97d4b73ff4ba89200061e2ae3617d8c` |
| [model/checkin.go](https://github.com/QuantumNous/new-api/blob/6e40d9a639ff048ac4e0ac6634b724a8c16215cb/model/checkin.go) | `2872802ea456d689ec7623e9643c512aba7734ef` | `d0d2dcb514b43e5d29b7c0e9607783eef7b2830b72438b907f46cc2deef2cd0b` |
| [checkin_setting.go](https://github.com/QuantumNous/new-api/blob/6e40d9a639ff048ac4e0ac6634b724a8c16215cb/setting/operation_setting/checkin_setting.go) | `dd4e359452b62ab2e34ce197f9958d69e895affa` | `968d550afe79eaabc1af820eba43cbab1544d62b1797ac09d6d0823f88ff17c8` |
| [quota_setting.go](https://github.com/QuantumNous/new-api/blob/6e40d9a639ff048ac4e0ac6634b724a8c16215cb/setting/operation_setting/quota_setting.go) | `ae1eb76b00a71fdd0d0ed10e91ff609fde37f39f` | `e804aca44cfe39c2b58b67f1a7821dc3749e9500f9e4a5c1c54e4b7e734337e9` |

SHA-256是经PowerShell写成UTF-8的本地研究副本摘要，不冒充原始HTTP字节摘要；上游内容身份以固定提交和tree内blob为准。未把完整上游源码复制到本项目产品目录。

## 能确认的字段与不能推断的事实

- `GetSelf`投影账号`quota`、`used_quota`、`request_count`，其中quota与used_quota是两个独立字段。原生额度可保存为原始额度单位，不能把旧USD余额反乘固定倍数伪造成原始值；该源码本身也不能证明实际部署的付款币种。
- 公共status暴露`quota_per_unit`、`quota_display_type`及自定义货币符号/汇率。这些是独立站点显示/换算设置，必须与该站点实际观察绑定；货币符号不是ISO币种，展示设置不是付款资产证明。将来未采集status时，只能显示原生quota与未知换算。
- 签到状态只发布启用/奖励范围/统计；设置类型也只有enabled/min/max。检查过的接口没有发布带时区的下一次签到reset时间。
- 该提交按上游进程`time.Now().Format("2006-01-02")`判断签到日期。其进程时区不能由客户端的Site/Account.Timezone推知；也不能由代码默认值替某个部署确认“北京时间零点重置”。当前应明确上游实际重置未知，用户配置的本地调度时区另列。
- 签到`quota_awarded`是额度奖励；将来原生奖励与已确认余额差值并列时，不把两者相加，不将额度数直接标美元。

本次未核对Veloera/Sub2API/AnyRouter各自固定版本的原生单位或重置接口，不能把New API字段语义扩展为全平台注册能力。四种管理adapter失败矩阵使用合成响应，仅证明本地分类和请求边界。

## 下一批最小实现边界

1. 先为New API的`/api/user/self`原生quota观察增加可追溯、独立于折算余额的可选事实：原始值/单位/来源字段/观察时间/协议来源。缺失、非有限或超出可精确表达范围时保持unknown；零必须有上游字段证据。
2. 事实通过现有已知结果journal/receipt同一持久路径落库；旧事件无新字段时编码/hash不变。旧事件重放、确认丢失、乱序和部分刷新失败需先锁定测试，避免另建不可恢复内存缓存。
3. 管理员只读说明读取最后观察，区分当前/过期/未知；面板不会因此探测status或发上游请求。显示原生quota时继续保留既有余额历史口径，未证实的换算与付款资产不展示确定金额。
4. 本地调度时区和上游reset事实分别建模；目前来源不支持发布准确reset，呈现未知并说明证据不足。后续只有固定协议字段或明确现场证据才允许记录实际上游时区/时刻。

以上是下一批边界，尚未实现持久化字段或新增资产UI，不计L01完成。需先补短设计、迁移/恢复测试和实现计划；不得用此研究文档代替功能交付。
